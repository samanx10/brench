package insights

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// Thresholds. docs/guide/reading-results.md lists each one with its rule;
// keep the two in step.
const (
	// ErrorPctCritical: at or above this share of failed requests (timeouts
	// excluded) the latency of the run is not worth reading.
	ErrorPctCritical = 5.0
	// ErrorPctWarning: at or above this share failures are a warning; any
	// failure below it is still listed as info.
	ErrorPctWarning = 1.0
	// TimeoutPctCritical: at or above this share of timed-out requests.
	TimeoutPctCritical = 5.0

	// TailRatioWarning: service-time p99 this many times its p50 is a stall.
	// Below it, down to loadtest's stall ratio (5x), the tail is info.
	TailRatioWarning = 10.0
	// StallMinMs: a tail warning ("the target stalled") needs a p99 of at
	// least this; below it a big p99/p50 ratio on sub-millisecond numbers
	// stays the info "tail" finding.
	StallMinMs = 20.0

	// OmissionGapMinMs and OmissionGapRatio: corrected p99 minus service
	// p99 is significant when over 1 ms and over 10% of service p99 (the
	// engine's omission verdict uses the same test).
	OmissionGapMinMs = 1.0
	OmissionGapRatio = 0.10

	// QueueDelayMinMs: a request that started less than this after its
	// slot (and under a tenth of the interval between requests) was late
	// by timer and scheduler jitter, not by waiting for a free sender.
	// Windows timers alone are 0.3-0.6 ms late (brench doctor).
	QueueDelayMinMs = 2.0
	// JitterGapMs: a gap from late starts under this is timer jitter: an
	// info finding, not a warning.
	JitterGapMs = 5.0

	// RateMissRatio: a constant-rate run that achieved less than this share
	// of its target rate (ramp accounted for) missed it; under
	// RateMissCritical it is critical.
	RateMissRatio    = 0.95
	RateMissCritical = 0.5

	// ClientCPUWarnPct: the load generator's own CPU share (Extra, else
	// environment.clientCpuPct, or an agent's) above this means brench may
	// have set the pace.
	ClientCPUWarnPct = 85.0

	// ChurnFactor and ChurnMinConns: more new connections than ChurnFactor
	// per concurrent sender (and at least ChurnMinConns) means connections
	// are not reused.
	ChurnFactor   = 4
	ChurnMinConns = 50

	// WarmupRatio and WarmupMinIntervals: the first second's p50 or p99 at
	// least WarmupRatio times the median of the later seconds (and 0.5 ms
	// or 1 ms above it), in a run with at least WarmupMinIntervals seconds
	// and no warmup.
	WarmupRatio        = 2.0
	WarmupMinIntervals = 5
	// WarmupRecurRatio: a later second whose p99 reaches this share of the
	// first second's p99 means the slowness recurs: not a warm-up.
	WarmupRecurRatio = 0.8

	// SaturationMinIntervals, SaturationLatencyRise, SaturationRPSFlat: in a
	// run with enough seconds, the last third's median p50 at least
	// SaturationLatencyRise times the first third's (and 1 ms above it)
	// while the median rate did not rise more than SaturationRPSFlat.
	SaturationMinIntervals = 6
	// QueueMinIntervals: a tail is read as a growing queue at the target
	// (finding target-queue, not stall) only over at least this many
	// windows with requests.
	QueueMinIntervals     = 4
	SaturationLatencyRise = 1.5
	SaturationRPSFlat     = 1.05

	// WorkersMinRatio: a run with worker stages is read by comparing the
	// seconds near its fewest scheduled workers with the seconds near its
	// most (IntervalStat.Workers), when the most is at least this many times
	// the fewest. Latency "rose with workers" when p50 rose by
	// SaturationLatencyRise (and 1 ms); throughput "kept up" when it grew by
	// at least WorkersScaleShare of the worker ratio.
	WorkersMinRatio   = 2.0
	WorkersScaleShare = 0.8

	// ShortRunSec: measured windows shorter than this are short.
	ShortRunSec = 10.0
	// MinSamplesP99 and MinSamplesP999: below these counts p99 and p99.9
	// are the maximum or close to it.
	MinSamplesP99  = 100
	MinSamplesP999 = 1000
)

type rule func(*ctx) []Finding

var rules = []rule{
	ruleStatus, ruleErrors, ruleTimeouts, ruleAssertions, ruleSLO, ruleRateMissed, ruleOmission,
	ruleTail, ruleSaturation, ruleChurn, ruleWarmup, ruleSamples, ruleShortRun, ruleClosedLoop,
	ruleClientCPU, ruleInsecureTLS, ruleWorkers, ruleBaseline, ruleTrend,
	ruleTailCause, ruleLittle, ruleCapacity,
}

// ruleWorkers reads a run with worker stages (--stages 30s:10w,...): did
// latency rise and throughput stop growing as workers were added?
func ruleWorkers(c *ctx) []Finding {
	var lo, hi float64
	for _, x := range c.r.Intervals {
		if x.Workers <= 0 || x.Requests == 0 {
			continue
		}
		if lo == 0 || x.Workers < lo {
			lo = x.Workers
		}
		hi = max(hi, x.Workers)
	}
	if lo <= 0 || hi < WorkersMinRatio*lo {
		return nil
	}
	band := (hi - lo) / 4
	part := func(near func(float64) bool) (w, p50, rps float64, n int) {
		var ws, ls, rs []float64
		for _, x := range c.r.Intervals {
			if x.Workers <= 0 || x.Requests == 0 || !near(x.Workers) {
				continue
			}
			ws, ls, rs = append(ws, x.Workers), append(ls, x.P50Ms), append(rs, x.RPS)
		}
		return median(ws), median(ls), median(rs), len(ws)
	}
	w0, l0, r0, n0 := part(func(w float64) bool { return w <= lo+band })
	w1, l1, r1, n1 := part(func(w float64) bool { return w >= hi-band })
	if n0 == 0 || n1 == 0 || w0 <= 0 || l0 <= 0 || r0 <= 0 {
		return nil
	}
	kept := r1 >= r0*(1+WorkersScaleShare*(w1/w0-1))
	rose := l1 >= SaturationLatencyRise*l0 && l1-l0 >= 1
	at := func(w float64) string { return strconv.FormatFloat(math.Round(w*10)/10, 'f', -1, 64) }
	if !rose {
		if !kept {
			return nil
		}
		return one(Finding{ID: "workers", Severity: Info, score: w1 / w0,
			Title: fmt.Sprintf("Throughput grew with workers (%s req/s at ~%s to %s at ~%s) and p50 held", fmtRate(r0), at(w0), fmtRate(r1), at(w1)),
			Detail: fmt.Sprintf("p50 was %s near %s workers and %s near %s: the target absorbed the extra concurrency without queueing it.",
				fmtMs(l0), at(w0), fmtMs(l1), at(w1))})
	}
	f := Finding{ID: "workers", Severity: Warning, score: l1 / l0,
		Title: fmt.Sprintf("Latency rose with worker count (p50 %s at ~%s workers to %s at ~%s)", fmtMs(l0), at(w0), fmtMs(l1), at(w1))}
	if kept {
		f.Severity = Info
		f.Detail = fmt.Sprintf("Throughput still grew (%s to %s req/s), so the target did more work, but each request waited longer: it is getting close to its limit.",
			fmtRate(r0), fmtRate(r1))
		f.Next = fmt.Sprintf("Add a stage above %s workers to find where throughput stops growing.", at(w1))
	} else {
		f.Detail = fmt.Sprintf("Throughput went from %s to %s req/s, much less than the %sx more workers: the extra requests queue inside the target instead of being served. Its limit is below ~%s concurrent requests.",
			fmtRate(r0), fmtRate(r1), at(w1/w0), at(w1))
		f.Next = fmt.Sprintf("Rerun at a fixed rate below the limit (--rate %d) to see what users would wait at that load.", niceRate(c.rateOf(r1)*0.8))
	}
	return one(f)
}

// ruleInsecureTLS notes a run that skipped certificate checks (-k).
func ruleInsecureTLS(c *ctx) []Finding {
	if c.r.Environment == nil || !c.r.Environment.InsecureTLS {
		return nil
	}
	return one(Finding{ID: "insecure-tls", Severity: Info,
		Title:  "Certificate checks were off (-k/--insecure)",
		Detail: "TLS still ran, but this result is not comparable with one that verified the certificate, and it proves nothing about the certificate itself.",
		Next:   "Trust the server's CA with --cacert FILE instead of -k for numbers you will compare or quote."})
}

func one(f Finding) []Finding { return []Finding{f} }

// ---------- run status ----------

func ruleStatus(c *ctx) []Finding {
	var fs []Finding
	r := c.r
	target := shellWord(c.cfg.URL)
	if c.cfg.URL == "" {
		target = "URL"
	}
	switch {
	case r.Test.Status == models.StatusFailed:
		msg := strings.TrimSpace(r.Test.Error)
		if msg == "" {
			msg = "no error text recorded"
		}
		fs = append(fs, Finding{ID: "run-failed", Severity: Critical, Trust: TrustLow,
			Title:  "The run failed: " + msg,
			Detail: "Any numbers below are partial at best.",
			Next:   "Fix the error and rerun; `brench doctor " + target + "` checks the target first."})
	case c.total == 0:
		fs = append(fs, Finding{ID: "no-requests", Severity: Critical, Trust: TrustLow,
			Title:  "No requests completed in the measured window",
			Detail: "Nothing was measured, so there is nothing to judge.",
			Next:   "Check that the target answers: `brench doctor " + target + "`."})
	case r.Test.Status == models.StatusCancelled:
		fs = append(fs, Finding{ID: "cancelled", Severity: Info, Trust: TrustMedium,
			Title:  "Stopped early after " + fmtSec(math.Round(r.DurationSec*10)/10),
			Detail: "The numbers cover only the part that ran."})
	}
	if r.Partial {
		missing, all := 0, 0
		if r.Environment != nil {
			for _, a := range r.Environment.Agents {
				all++
				if a.Status == models.StatusFailed {
					missing++
				}
			}
		}
		t := "Some load agents did not report"
		if all > 0 {
			t = fmt.Sprintf("%d of %d load agents did not report", missing, all)
		}
		fs = append(fs, Finding{ID: "partial", Severity: Warning, Trust: TrustMedium,
			Title:  t,
			Detail: "Totals, throughput and percentiles cover only the agents that reported, so the load was lower than configured.",
			Next:   "See each agent's error in the setup section, fix it and rerun."})
	}
	return fs
}

// ---------- failures ----------

type failClass struct {
	name string
	n    int64
	code int // HTTP status, 0 for an error category
}

// failures lists failure classes other than timeouts, largest first.
func (c *ctx) failures() []failClass {
	var out []failClass
	for code, n := range c.statusCodes() {
		if code >= 400 && n > 0 {
			out = append(out, failClass{name: "HTTP " + strconv.Itoa(code), n: n, code: code})
		}
	}
	for k, n := range c.errors() {
		if k != "timeout" && n > 0 {
			out = append(out, failClass{name: k, n: n})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].n != out[j].n {
			return out[i].n > out[j].n
		}
		return out[i].name < out[j].name
	})
	return out
}

// firstFailure is the earliest failed sample: seconds into the window and
// what it was. ok is false when no sample failed.
func (c *ctx) firstFailure(skipTimeouts bool) (t float64, what string, ok bool) {
	best := math.Inf(1)
	for _, s := range c.r.Samples {
		failed := false
		label := ""
		switch {
		case s.OK != nil:
			failed = !*s.OK
			label = s.Error
		case s.Status == 0:
			failed, label = true, s.Error
		case s.Status >= 400:
			failed, label = true, "HTTP "+strconv.Itoa(s.Status)
		}
		if !failed || (skipTimeouts && label == "timeout") {
			continue
		}
		if label == "" {
			label = "no response"
		}
		if s.T < best {
			best, what = s.T, label
		}
	}
	if math.IsInf(best, 1) {
		return 0, "", false
	}
	return best, what, true
}

// failuresClustered reports whether the failures sit in part of the run:
// at least 3 one-second windows, and failures missing from a third or more
// of those that sent requests. Failures in nearly every window (a flaky
// endpoint) have no moment worth pointing the logs at.
func (c *ctx) failuresClustered() bool {
	var with, failing int
	for _, iv := range c.r.Intervals {
		if iv.Requests == 0 {
			continue
		}
		with++
		if iv.Failed > 0 {
			failing++
		}
	}
	return with >= 3 && failing*3 <= with*2
}

func nextForFailure(f failClass, firstAt string) string {
	switch {
	case f.code == 429:
		return "The target is rate-limiting this client: lower --rate or -c, or raise its limit for the test."
	case f.code == 404:
		return "Check the URL path: send one request by hand (`brench curl` or curl) and compare."
	case f.code == 401 || f.code == 403:
		return "Add the credentials the target expects, e.g. -H \"Authorization: Bearer $TOKEN\", and check them with one request first."
	case f.code >= 500:
		return "Check the target's logs" + firstAt + "; a 5xx under load is often an exhausted pool or a failing dependency. Then rerun at a lower --rate to find where errors start."
	case f.code >= 400:
		return "Send one request by hand (`brench curl` or curl) and check the method, headers and body: a 4xx means the request itself was refused."
	}
	switch name := f.name; {
	case name == "connection refused":
		return "Check the target is listening on that address; if it fails only under load, lower -c or set --max-dials-per-sec 200 so its accept queue does not overflow."
	case name == "connection reset" || strings.Contains(name, "closed by server"):
		return "The target dropped connections: check its connection limit and keep-alive timeout, and its logs for crashes or restarts" + firstAt + "."
	case strings.Contains(name, "HTTP response to HTTPS client"):
		return "The server speaks plain HTTP on that port: use http:// instead of https://."
	case name == "TLS failure":
		return "Check the certificate and host name; brench verifies certificates."
	case name == "DNS failure":
		return "Check that the host name resolves from this machine."
	case strings.HasPrefix(name, "blocked"):
		return "If the target is yours (loopback or LAN), add --allow-private."
	case name == "cut off at end of run":
		return "These were still in flight when the run ended: the target fell behind at the end. Read the per-second chart for when it slowed."
	case strings.HasPrefix(name, "grpc "):
		return "Check the server's logs for that status; Unavailable or ResourceExhausted under load mean it is overloaded."
	case name == "unexpected response":
		return "Replies did not contain the expected text: check --expect against one reply."
	case name == "invalid request":
		return "A template did not render to a valid request: check the scenario's {{.Vars}} and extract rules."
	}
	return "Look at the target's logs" + firstAt + " and send one request by hand to see the failure."
}

func ruleErrors(c *ctx) []Finding {
	if c.total == 0 {
		return nil
	}
	classes := c.failures()
	var n int64
	for _, f := range classes {
		n += f.n
	}
	// the failed count is the authority; the classes only break it down
	if rest := c.failed - c.errors()["timeout"]; rest > n {
		n = rest
	}
	if n == 0 {
		return nil
	}
	if len(classes) == 0 {
		classes = []failClass{{name: "no status or error recorded", n: n}}
	}
	pct := 100 * float64(n) / float64(c.total)
	var parts []string
	for i, f := range classes {
		if i == 3 {
			break
		}
		parts = append(parts, fmtInt(f.n)+" x "+f.name)
	}
	f := Finding{ID: "errors", Severity: Info, score: pct,
		Title: fmt.Sprintf("%s of requests failed (mostly %s)", fmtPct(pct), classes[0].name)}
	if len(classes) == 1 {
		f.Title = fmt.Sprintf("%s of requests failed (all %s)", fmtPct(pct), classes[0].name)
	}
	f.Detail = "Failures: " + strings.Join(parts, ", ") + "."
	firstAt := ""
	if t, what, ok := c.firstFailure(true); ok {
		f.Detail += fmt.Sprintf(" The first failure (%s) came %s.", what, when(t))
		firstAt = fmt.Sprintf(" around %.1f s into the run", t)
		if t < 0.05 {
			firstAt = " from the start of the run"
		}
		if !c.failuresClustered() {
			// a moment to look at only helps when failures started
			// somewhere; 10% random 500s have no such moment
			firstAt = ""
		}
	}
	switch {
	case pct >= ErrorPctCritical:
		f.Severity, f.Trust = Critical, TrustLow
		f.Detail += " Latency of failed requests is not comparable: fix this before reading the latency."
	case pct >= ErrorPctWarning:
		f.Severity, f.Trust = Warning, TrustMedium
	}
	f.Next = nextForFailure(classes[0], firstAt)
	return one(f)
}

func ruleTimeouts(c *ctx) []Finding {
	n := c.errors()["timeout"]
	if n == 0 || c.total == 0 {
		return nil
	}
	pct := 100 * float64(n) / float64(c.total)
	to := c.cfg.TimeoutSeconds
	if to <= 0 {
		to = 10
	}
	f := Finding{ID: "timeouts", Severity: Warning, Trust: TrustMedium, score: pct,
		Title: fmt.Sprintf("%s %s (%s) timed out after %d s", fmtInt(n), plural(n, "request", "requests"), fmtPct(pct), to),
		Detail: "A timed-out request got no full response within --timeout; it is a failure, and the slowest real latency is " +
			"hidden behind the timeout.",
		Next: fmt.Sprintf("If the target is only slow, raise --timeout above the latency you expect (now %d s); "+
			"if it stops answering, the per-second chart shows when.", to)}
	if t, _, ok := c.firstFailure(false); ok {
		f.Detail += " The first one came " + when(t) + "."
	}
	if pct >= TimeoutPctCritical {
		f.Severity, f.Trust = Critical, TrustLow
	}
	return one(f)
}

func ruleAssertions(c *ctx) []Finding {
	a := c.r.Assertions
	if a == nil || a.Passed {
		return nil
	}
	n := len(a.Failures)
	t := fmt.Sprintf("%d %s failed", n, map[bool]string{true: "assertion", false: "assertions"}[n == 1])
	if n > 0 {
		t += ": " + a.Failures[0]
	}
	return one(Finding{ID: "assertions", Severity: Critical, score: float64(n), Title: t,
		Detail: strings.Join(a.Failures, " "),
		Next:   "Fix what the failure names, or adjust the limit in the config if it was set wrong."})
}

// ruleSLO reads the slo block (brench run --slo, slo in a config). A miss
// is critical: the run did what it was asked to check and the service did
// not meet it. An unmeasured check (no requests) is a miss too.
func ruleSLO(c *ctx) []Finding {
	s := c.r.SLO
	if s == nil || s.Pass {
		return nil
	}
	var missed []string
	for _, ch := range s.Checks {
		if !ch.Pass {
			missed = append(missed, slo.Describe(ch))
		}
	}
	n := len(missed)
	if n == 0 {
		return nil
	}
	t := fmt.Sprintf("SLO missed: %s", missed[0])
	if n > 1 {
		t = fmt.Sprintf("SLO missed (%d of %d checks): %s", n, len(s.Checks), missed[0])
	}
	detail := "Missed: " + strings.Join(missed, "; ") + ". brench run exits 1 on a miss, so CI fails on it."
	if a := c.r.Aborted; a != nil {
		detail = a.Reason + " " + detail
	}
	return one(Finding{ID: "slo", Severity: Critical, score: float64(n), Title: t,
		Detail: detail,
		Next:   "Look at the findings below for why, or change the objective in --slo if it was set wrong."})
}

// ---------- rate and queueing ----------

func (c *ctx) dropped() int64 {
	d := c.r.Metrics.DroppedIterations
	if om := c.r.Omission; om != nil && om.DroppedIterations > d {
		d = om.DroppedIterations
	}
	return d
}

func ruleRateMissed(c *ctx) []Finding {
	if !c.open || c.target <= 0 || c.total == 0 || c.r.Throughput <= 0 {
		return nil
	}
	expect := c.target
	full := float64(c.cfg.RequestsPerSecond)
	if ramp, w, d := float64(c.cfg.RampUpSeconds), float64(c.cfg.WarmupSeconds), c.r.DurationSec; ramp > w && d > 0 && len(c.cfg.Stages) == 0 && (c.r.TargetRPS == 0 || c.r.TargetRPS >= full) {
		// An older result whose target is the full rate: the rate ramps
		// linearly from 0 at the run start, so the average over the measured
		// window [w, w+d] is lower. Newer results carry that average already.
		due := func(t float64) float64 {
			if t < ramp {
				return c.target * t * t / (2 * ramp)
			}
			return c.target * (ramp/2 + t - ramp)
		}
		expect = (due(w+d) - due(w)) / d
	}
	got := c.rateOf(c.r.Throughput)
	if got >= RateMissRatio*expect {
		return nil
	}
	share := got / expect
	f := Finding{ID: "rate-missed", Severity: Warning, Trust: TrustMedium, score: 1 - share,
		Title: fmt.Sprintf("Reached %s of the %s %s target (%.0f%%)", fmtRate(got), fmtRate(c.target), c.rateUnit(), 100*share)}
	if share < RateMissCritical {
		f.Severity = Critical
	}
	senders := c.senders()
	if d := c.dropped(); d > 0 {
		f.Detail = fmt.Sprintf("%s scheduled %s were dropped because all %d senders (--max-in-flight) were busy.", fmtInt(d), SlotNoun(c.r), senders)
		avg := c.r.Latency.Avg
		if st := c.r.ServiceTime; st != nil && st.Avg > 0 {
			avg = st.Avg
		}
		if avg > 0 {
			capacity := float64(senders) / (avg / 1000)
			f.Detail += fmt.Sprintf(" At %s per request, %d senders can finish about %s req/s.", fmtMs(avg), senders, fmtRate(capacity))
			// A sender holds a slot for every request it sends for it (all
			// steps of a sequence iteration).
			if c.rateOf(capacity) < c.target {
				need := int(math.Ceil(c.target / c.share * avg / 1000 * 1.5))
				f.Next = fmt.Sprintf("Raise the in-flight cap (--max-in-flight %d), or lower the rate (--rate %d) to measure what the target sustains.", need, niceRate(got*0.9))
			}
		}
		if f.Next == "" {
			f.Next = fmt.Sprintf("Lower the rate (--rate %d): the target cannot finish requests faster.", niceRate(got*0.9))
		}
	} else {
		f.Detail = "No request was dropped, so brench itself could not send on schedule."
		f.Next = "Check this machine's CPU (close busy programs), or split the load across machines with --agents."
	}
	f.Detail += " The latency above describes this lower load, not the rate you asked for."
	return one(f)
}

// ruleOmission compares p99 from the intended send with service-time p99.
func ruleOmission(c *ctx) []Finding {
	om, st := c.r.Omission, c.r.ServiceTime
	if !c.open || om == nil || !om.Corrected || st == nil || st.P99 <= 0 || c.total == 0 {
		return nil
	}
	lat := c.r.Latency.P99
	gap := lat - st.P99
	if !(gap > OmissionGapMinMs && lat > (1+OmissionGapRatio)*st.P99) {
		return nil
	}
	ratio := lat / st.P99
	if Queued(om, gap, c.r.TargetRPS) || c.dropped() > 0 {
		return one(Finding{ID: "queueing", Severity: Warning, score: ratio,
			Title: fmt.Sprintf("Requests queued: users waited p99 %s, the target answered in %s", fmtMs(lat), fmtMs(st.P99)),
			Detail: fmt.Sprintf("Measured from when each request was due, p99 is %s; from the actual send it is %s. The %s difference "+
				"is time requests waited for a free sender while the target was slow (longest wait %s). A closed-loop tool would not show it.",
				fmtMs(lat), fmtMs(st.P99), fmtMs(gap), fmtMs(om.MaxQueueDelayMs)),
			Next: fmt.Sprintf("Lower --rate until the two p99s meet: that is what the target sustains at this latency (try --rate %d).",
				niceRate(c.rateOf(c.r.Throughput)*0.7))})
	}
	if gap < JitterGapMs {
		f := Finding{ID: "timer-jitter", Severity: Info, score: ratio,
			Title: fmt.Sprintf("Timer jitter: p99 %s from the schedule vs %s service time", fmtMs(lat), fmtMs(st.P99)),
			Detail: fmt.Sprintf("No request waited for a free sender: the %s gap is the load generator starting requests a little late "+
				"(timers and scheduler), not queueing at the target. At this size it does not change what the target did.", fmtMs(gap)),
			Next: "Nothing to change at the target. Read service time for the target; close busy programs here for tighter timing."}
		if om.LateStartsPct > 0 {
			f.Detail = fmt.Sprintf("%s of requests started more than 1 ms late. ", fmtPct(om.LateStartsPct)) + f.Detail
		}
		return one(f)
	}
	f := Finding{ID: "client-bottleneck", Severity: Warning, Trust: TrustMedium, score: ratio,
		Title:  fmt.Sprintf("brench started requests late: p99 %s from the schedule vs %s service time", fmtMs(lat), fmtMs(st.P99)),
		Detail: "No request waited for a free sender, so the gap is the load generator's timers and scheduler, not queueing at the target.",
		Next:   "Close busy programs on this machine, lower --rate, or split the load across machines with --agents; then rerun."}
	if om.LateStartsPct > 0 {
		f.Detail = fmt.Sprintf("%s of requests started more than 1 ms late. ", fmtPct(om.LateStartsPct)) + f.Detail
	}
	return one(f)
}

// ruleTail reads the shape of service time (latency itself on a closed run).
func ruleTail(c *ctx) []Finding {
	if c.total == 0 || c.count < MinSamplesP99 {
		return nil
	}
	st := &c.r.Latency
	if c.open && c.r.ServiceTime != nil {
		st = c.r.ServiceTime
	}
	if !loadtest.ServiceStalled(st) {
		return nil
	}
	ratio := st.P99 / st.P50
	if ph := c.r.Phases; c.open && ph != nil && ph.TTFB.Count > 0 && 2*ph.TTFB.P99 < st.P99 {
		return one(Finding{ID: "client-bottleneck", Severity: Warning, Trust: TrustLow, score: ratio,
			Title: fmt.Sprintf("The slow time was in brench, not the target: first byte p99 is only %s", fmtMs(ph.TTFB.P99)),
			Detail: fmt.Sprintf("Service time p99 is %s, but the target sent its first byte within %s at p99: the rest went to "+
				"connection setup or to brench not getting CPU.", fmtMs(st.P99), fmtMs(ph.TTFB.P99)),
			Next: "Check this machine's CPU and the Connect row under \"Where the time went\"; --warmup 5s opens connections before measuring, --agents spreads the load."})
	}
	what := "service time"
	title := fmt.Sprintf("Slow tail: p99 is %s p50 (%s vs %s)", fmtX(ratio), fmtMs(st.P99), fmtMs(st.P50))
	if st != &c.r.Latency {
		// an open run: these are service-time numbers, not the headline
		// p50/p99 printed above them, so say which
		title = fmt.Sprintf("Slow tail: %s p99 is %s p50 (%s vs %s)", what, fmtX(ratio), fmtMs(st.P99), fmtMs(st.P50))
	}
	f := Finding{ID: "tail", Severity: Info, score: ratio,
		Title: title,
		Detail: fmt.Sprintf("Most requests were fast, but 1 in 100 took more than %s. Spikes at a regular interval in the per-second "+
			"p99 point to garbage collection, a cron job or a cache refresh; one long spike to a stalled dependency.", fmtMs(st.P99)),
		Next: "Profile or trace the target during a rerun and line its logs up with the per-second p99."}
	switch {
	case st.P99 < StallMinMs:
		// 11 ms against a 0.3 ms p50 is a big ratio but not an alarm: the
		// slow requests were still quick. Keep it as the info finding.
	case ratio >= TailRatioWarning && c.open:
		if q, ok := queueBuilt(c.r.Intervals); ok {
			// Latency and requests in flight rose together through the
			// run: the slow requests waited in a queue that kept growing,
			// which is overload at this rate, not a pause.
			f.ID, f.Severity = "target-queue", Warning
			f.Title = fmt.Sprintf("The target queued requests: %s p99 is %s its p50 (%s vs %s) as its queue grew", what, fmtX(ratio), fmtMs(st.P99), fmtMs(st.P50))
			f.Detail = fmt.Sprintf("Per second, p50 rose from %s in the first seconds to %s in the last while requests in flight went from %.0f to %.0f: "+
				"requests waited inside the target for a free worker or connection, longer the longer the run went. That is overload at this rate, "+
				"not a stall (a pause the target recovers from).", fmtMs(q.p0), fmtMs(q.p1), q.n0, q.n1)
			f.Next = fmt.Sprintf("Lower --rate below what the target sustains (try --rate %d), or find the highest rate that meets your objective with brench find.",
				niceRate(c.rateOf(c.r.Throughput)*0.7))
			return one(f)
		}
		// requests went out on schedule and did not pile up: the tail is
		// the target pausing
		f.ID, f.Severity = "stall", Warning
		f.Title = fmt.Sprintf("The target stalled: %s p99 is %s its p50 (%s vs %s)", what, fmtX(ratio), fmtMs(st.P99), fmtMs(st.P50))
	case ratio >= TailRatioWarning:
		// closed loop: latency also holds the client's own scheduling
		f.Severity = Warning
	}
	if p := periodicSpikes(c.r.Intervals); p > 0 {
		f.Detail += fmt.Sprintf(" Here the per-second p99 spikes about every %d s.", p)
	}
	if !c.open {
		f.Detail += " This was a closed loop, so users waiting behind those slow requests are not counted: --rate shows them."
	}
	return one(f)
}

// queueRise is how the per-second p50 and requests in flight moved
// between the first and last third of a run.
type queueRise struct{ p0, p1, n0, n1 float64 }

// queueBuilt reports whether a queue grew through the run: the last
// third's median p50 at least SaturationLatencyRise times the first's
// (and 1 ms more), with the requests in flight rising as much (and by at
// least 2). Needs QueueMinIntervals windows; a change of load (segments)
// is the caller's to rule out.
func queueBuilt(iv []models.IntervalStat) (queueRise, bool) {
	var xs []models.IntervalStat
	for _, x := range iv {
		if x.Requests > 0 {
			xs = append(xs, x)
		}
	}
	n := len(xs)
	if n < QueueMinIntervals {
		return queueRise{}, false
	}
	k := max(n/3, 1)
	part := func(w []models.IntervalStat) (p50, inflight float64) {
		var a, b []float64
		for _, x := range w {
			a, b = append(a, x.P50Ms), append(b, float64(x.InFlight))
		}
		return median(a), median(b)
	}
	var q queueRise
	q.p0, q.n0 = part(xs[:k])
	q.p1, q.n1 = part(xs[n-k:])
	ok := q.p0 > 0 && q.p1 >= SaturationLatencyRise*q.p0 && q.p1-q.p0 >= 1 &&
		q.n1 >= SaturationLatencyRise*q.n0 && q.n1-q.n0 >= 2
	return q, ok
}

// periodicSpikes returns the spacing in seconds of per-second p99 spikes
// (seconds whose p99 is at least 3x the run's median second) when they
// repeat at one spacing at least three times, else 0.
func periodicSpikes(iv []models.IntervalStat) int {
	if len(iv) < 6 {
		return 0
	}
	p99 := make([]float64, len(iv))
	for i, x := range iv {
		p99[i] = x.P99Ms
	}
	med := median(p99)
	var at []int
	for i, v := range p99 {
		if med > 0 && v >= 3*med && v-med > 1 {
			at = append(at, i)
		}
	}
	if len(at) < 3 {
		return 0
	}
	gap := at[1] - at[0]
	for i := 2; i < len(at); i++ {
		if at[i]-at[i-1] != gap {
			return 0
		}
	}
	return gap
}

// ruleSaturation: latency climbed through the run while throughput did not.
func ruleSaturation(c *ctx) []Finding {
	iv := c.r.Intervals
	n := len(iv)
	// A load changed while the run went (live controls) makes the first and
	// last thirds different loads: comparing them says nothing.
	if n < SaturationMinIntervals || c.total == 0 || len(c.r.Segments) > 0 {
		return nil
	}
	k := n / 3
	part := func(xs []models.IntervalStat) (p50, rps float64) {
		var a, b []float64
		for _, x := range xs {
			if x.Requests == 0 {
				continue
			}
			a, b = append(a, x.P50Ms), append(b, x.RPS)
		}
		return median(a), median(b)
	}
	l0, r0 := part(iv[:k])
	l1, r1 := part(iv[n-k:])
	if l0 <= 0 || r0 <= 0 || l1 < SaturationLatencyRise*l0 || l1-l0 < 1 || r1 > SaturationRPSFlat*r0 {
		return nil
	}
	verb := "stayed near"
	if r1 < 0.9*r0 {
		verb = "fell to"
	}
	f := Finding{ID: "saturation", Severity: Warning, score: l1 / l0,
		Title: fmt.Sprintf("Latency climbed (p50 %s to %s) while throughput %s %s req/s", fmtMs(l0), fmtMs(l1), verb, fmtRate(r1)),
		Detail: fmt.Sprintf("Comparing the first and last %d seconds: more time per request at the same or lower throughput means work "+
			"is waiting inside the target. It is at its limit, or degrading as the run goes on (a leak, a growing queue).", k)}
	if c.open {
		f.Next = fmt.Sprintf("Find the knee: rerun at --rate %d and --rate %d and compare p99; check the target's CPU, memory and pools.",
			niceRate(c.rateOf(r1)*0.5), niceRate(c.rateOf(r1)*0.75))
	} else {
		f.Next = fmt.Sprintf("Rerun at a fixed rate below the limit (--rate %d) and watch the target's CPU, memory and pools during the run.",
			niceRate(c.rateOf(r1)*0.7))
	}
	return one(f)
}

// ruleChurn: many more new connections than senders.
func ruleChurn(c *ctx) []Finding {
	ph := c.r.Phases
	if ph == nil || ph.NewConns < ChurnMinConns || c.total == 0 {
		return nil
	}
	conc := int64(c.senders())
	if c.open {
		var peak int64
		for _, x := range c.r.Intervals {
			peak = max(peak, x.InFlight)
		}
		if peak > 0 {
			conc = peak
		}
	}
	if conc <= 0 || ph.NewConns < ChurnFactor*conc {
		return nil
	}
	setup := ""
	if ph.Connect.P50 > 0 {
		setup = " Each new one paid connect p50 " + fmtMs(ph.Connect.P50)
		if ph.TLS.P50 > 0 {
			setup += " plus TLS p50 " + fmtMs(ph.TLS.P50)
		}
		setup += "."
	}
	return one(Finding{ID: "connection-churn", Severity: Warning, score: float64(ph.NewConns) / float64(conc),
		Title: fmt.Sprintf("%s new connections for %d concurrent senders: connections were not reused", fmtInt(ph.NewConns), conc),
		Detail: fmt.Sprintf("Only %.1f%% of requests reused a connection.%s Connection setup is part of the latency above.",
			ph.ConnReusePct, setup),
		Next: "Check the target keeps connections alive (no `Connection: close`, idle timeout longer than the gap between requests). If closing is intended, the cost is real."})
}

// ruleWarmup: the first second was much slower than the rest.
func ruleWarmup(c *ctx) []Finding {
	iv := c.r.Intervals
	if len(iv) < WarmupMinIntervals || c.r.WarmupSec > 0 || c.cfg.WarmupSeconds > 0 || c.cfg.RampUpSeconds > 0 {
		return nil
	}
	first := iv[0]
	if first.Requests == 0 {
		return nil
	}
	var p50s, p99s []float64
	for _, x := range iv[1:] {
		if x.Requests > 0 {
			p50s, p99s = append(p50s, x.P50Ms), append(p99s, x.P99Ms)
		}
	}
	m50, m99 := median(p50s), median(p99s)
	// No later second may get nearly as slow (WarmupRecurRatio of the first
	// second's p99): a periodic stall that also hit second one is not a warm-up.
	for _, x := range iv[1:] {
		if x.P99Ms >= WarmupRecurRatio*first.P99Ms {
			return nil
		}
	}
	slow50 := m50 > 0 && first.P50Ms >= WarmupRatio*m50 && first.P50Ms-m50 >= 0.5
	slow99 := m99 > 0 && first.P99Ms >= WarmupRatio*m99 && first.P99Ms-m99 >= 1
	if !slow50 && !slow99 {
		return nil
	}
	return one(Finding{ID: "warm-up", Severity: Info, Trust: TrustMedium, score: first.P99Ms / math.Max(m99, 1e-9),
		Title:  fmt.Sprintf("The first second was slower: p99 %s, then about %s", fmtMs(first.P99Ms), fmtMs(m99)),
		Detail: "Start-up costs (new connections, cold caches, a JIT warming up) are counted in these numbers and raise the tail.",
		Next:   "Add --warmup 5s to apply load first and leave it out of every number."})
}

func ruleSamples(c *ctx) []Finding {
	if c.total == 0 || c.count == 0 {
		return nil
	}
	switch {
	case c.count < MinSamplesP99:
		return one(Finding{ID: "few-samples", Severity: Warning, Trust: TrustLow,
			Title:  fmt.Sprintf("Only %s: p99 is just the slowest one", requestsText(c.count)),
			Detail: "A percentile needs many samples: p99 needs 100+ to differ from the maximum, p99.9 needs 1,000+.",
			Next:   "Collect at least 1,000 requests: run longer (-d 30s) or faster."})
	case c.count < MinSamplesP999:
		return one(Finding{ID: "few-samples", Severity: Info,
			Title:  fmt.Sprintf("Under 1,000 requests (%s): p99.9 is close to the max", fmtInt(c.count)),
			Detail: "p99.9 rests on the slowest one or two requests; read p99 instead.",
			Next:   "Run longer (-d 30s) for a p99.9 you can quote."})
	}
	return nil
}

func ruleShortRun(c *ctx) []Finding {
	d := c.r.DurationSec
	if d <= 0 || d >= ShortRunSec || c.total == 0 || c.r.Test.Status == models.StatusCancelled {
		return nil
	}
	next := "For numbers to act on, measure at least 30 s: -d 30s."
	if planned := float64(c.cfg.DurationSeconds); planned > 0 && d < 0.9*planned && c.r.Test.Status == models.StatusCompleted {
		// it ended before its time was up: a request count (-n) or its
		// data ran out, so a longer -d would change nothing
		next = "For numbers to act on, measure at least 30 s: send more requests (a larger -n), or measure by time with -d 30s instead of -n."
	}
	return one(Finding{ID: "short-run", Severity: Info, Trust: TrustMedium,
		Title:  "Short run: " + shortRunSec(d) + " measured",
		Detail: "Over a few seconds one pause or hiccup moves the numbers a lot.",
		Next:   next})
}

func ruleClosedLoop(c *ctx) []Finding {
	if c.open || c.total == 0 || c.r.Throughput <= 0 {
		return nil
	}
	return one(Finding{ID: "closed-loop", Severity: Info,
		Title: "Closed loop: queueing users would feel is hidden",
		Detail: fmt.Sprintf("%s waited for its response before sending again, so when the target slowed "+
			"down brench sent less, and latency shows service time only.", eachConnection(c.cfg.Workers)),
		Next: fmt.Sprintf("Rerun at a fixed rate to measure what users wait: --rate %d (about 70%% of the %s %s reached).",
			niceRate(c.rateOf(c.r.Throughput)*0.7), fmtRate(c.rateOf(c.r.Throughput)), c.rateUnit())})
}

func ruleClientCPU(c *ctx) []Finding {
	pct, who := c.x.ClientCPUPct, ""
	if env := c.r.Environment; pct == 0 && env != nil {
		pct = env.ClientCPUPct
		for _, a := range env.Agents {
			if a.ClientCPUPct > pct {
				pct, who = a.ClientCPUPct, a.Label
			}
		}
	}
	if pct <= ClientCPUWarnPct {
		return nil
	}
	title := fmt.Sprintf("brench itself was busy: %.0f%% CPU", pct)
	if who != "" {
		title = fmt.Sprintf("%s was busy: %.0f%% CPU", who, pct)
	}
	fewer := "fewer workers (-c)"
	switch {
	case c.open:
		fewer = "a lower --rate"
	case c.cfg.Workers > 1:
		fewer = fmt.Sprintf("fewer workers (-c %d)", max(1, c.cfg.Workers/2))
	}
	return one(Finding{ID: "client-bottleneck", Severity: Warning, Trust: TrustMedium, score: pct / 100, direct: true,
		Title: title,
		Detail: "The load generator used almost all the CPU it may use. A saturated generator sends late and reads responses late, " +
			"so these numbers may be brench's limit, not the target's: throughput is a floor and latency may be too high.",
		Next: "Rerun with " + fewer + " and compare; if the numbers hold, they are the target's. Close busy programs, " +
			"or spread the load over more machines with --agents."})
}

func healthy(c *ctx) Finding {
	f := Finding{ID: "healthy", Severity: Info,
		Title: fmt.Sprintf("No failures at %s req/s", fmtRate(c.r.Throughput))}
	if c.failed > 0 {
		f.Title = fmt.Sprintf("Only %s of requests failed at %s req/s", fmtPct(c.errPct), fmtRate(c.r.Throughput))
	}
	if c.open {
		f.Title += " and no hidden queueing"
	}
	f.Title = c.w.Say(f.Title)
	f.Detail = c.w.Say("No rule found a problem: errors, timeouts, queueing, stalls, saturation, connection reuse and sample size were checked.")
	return f
}

// when says where in the measured window t (seconds) falls.
func when(t float64) string {
	if t < 0.05 {
		return "right at the start of the run"
	}
	return fmt.Sprintf("%.1f s into the run", t)
}

// shortRunSec prints a short run's length: tenths, or hundredths under a
// second, so a 50-request run is "0.01 s", never "0 s".
func shortRunSec(d float64) string {
	if d < 0.995 {
		return strconv.FormatFloat(math.Max(math.Round(d*100)/100, 0.01), 'f', 2, 64) + " s"
	}
	return fmtSec(math.Round(d*10) / 10)
}

// Queued reports whether a constant-rate run's gap between p99 from the
// schedule and service-time p99 (gapMs) came from requests waiting for a
// free sender, rather than from the load generator starting them late.
// Dropped requests always mean queueing. Otherwise the engine's verdict
// decides when it saw no backlog; else the longest wait must explain half
// the gap and be more than jitter: over QueueDelayMinMs and over a tenth of
// the interval between requests at rate (a 1 ms late start at 20 req/s,
// one request every 50 ms, is not a queue).
func Queued(om *models.OmissionReport, gapMs, rate float64) bool {
	if om == nil {
		return false
	}
	if om.DroppedIterations > 0 {
		return true
	}
	if strings.Contains(om.Verdict, loadtest.NoBacklogPhrase) {
		return false
	}
	floor := QueueDelayMinMs
	if rate > 0 {
		floor = max(floor, 100/rate) // a tenth of 1000/rate ms
	}
	return om.MaxQueueDelayMs >= gapMs/2 && om.MaxQueueDelayMs >= floor
}

// requestsText is "1 request" or "50 requests".
func requestsText(n int64) string {
	if n == 1 {
		return "1 request"
	}
	return fmtInt(n) + " requests"
}

// eachConnection is "Each of the 10 connections", or "The one connection".
func eachConnection(n int) string {
	if n == 1 {
		return "The one connection"
	}
	return fmt.Sprintf("Each of the %d connections", n)
}
