package insights

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

// Thresholds of the tail-cause, littles-law and capacity rules
// (docs/guide/reading-results.md lists them).
const (
	// TailCauseMinRatio and TailCauseMinMs: the slowest 1% must average at
	// least this many times the typical request, and this much more, for
	// the tail-cause finding.
	TailCauseMinRatio = 1.5
	TailCauseMinMs    = 0.5
	// TailCauseClientCPU: from this brench CPU share the tail-cause detail
	// warns that server wait and body time may hold brench reading late.
	TailCauseClientCPU = 70.0

	// LittleBusyMin: in a closed loop, throughput x mean latency (Little's
	// law: requests in flight) under this share of the workers means the
	// workers spent the rest of the time inside brench.
	LittleBusyMin = 0.75
	// LittleCapShare: in a fixed-rate run, requests in flight (throughput x
	// mean service time) at or above this share of the in-flight cap.
	LittleCapShare = 0.8

	// CapacityMinR2: the Universal Scalability Law fit must explain at
	// least this share of the throughput variance to be shown.
	CapacityMinR2 = 0.95
	// CapacityMinSigma: contention below this (and no peak) means the
	// levels measured scaled linearly: nothing to predict.
	CapacityMinSigma = 0.01
	// CapacityMaxExtrapolation: a peak beyond this many times the highest
	// concurrency measured is not predicted.
	CapacityMaxExtrapolation = 4.0
	// CapacityFallLevels and CapacityFallShare: a measured fall-off is at
	// least this many load levels past the best one, each this share or
	// more under its throughput.
	CapacityFallLevels = 2
	CapacityFallShare  = 0.05
	// CapacityPlateauLevels and CapacityPlateauSpan: without a fall-off,
	// a peak is named only on a measured plateau: at least this many
	// levels within CapacityFallShare of the best throughput, the most in
	// flight among them at least this many times the fewest.
	CapacityPlateauLevels = 3
	CapacityPlateauSpan   = 1.5
)

// tailPart is one part of the latency difference between the slowest 1%
// and typical requests.
type tailPart struct {
	key, label string
	tail, typ  float64
}

func (p tailPart) delta() float64 { return p.tail - p.typ }

func tailParts(tc *models.TailCause) []tailPart {
	t, m := tc.Tail, tc.Typical
	parts := []tailPart{
		{"ttfb", "server wait (time to first byte)", t.TTFBMs, m.TTFBMs},
		{"queue", "waiting to be sent (queued behind the schedule)", t.QueueMs, m.QueueMs},
		{"connect", "new connections (DNS, connect, TLS)", t.DNSMs + t.ConnectMs + t.TLSMs, m.DNSMs + m.ConnectMs + m.TLSMs},
		{"transfer", "reading the response body", t.TransferMs, m.TransferMs},
		{"other", "before the request was written (pooled connection wait, client time)", t.OtherMs, m.OtherMs},
	}
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].delta() > parts[j].delta() })
	return parts
}

// TailCause names where the slowest 1% of a run spent its extra time, in
// a few words ("server wait (time to first byte), 84% of the extra 120
// ms"); "" when the run has no tail-cause reading.
func TailCause(r models.FinalResult) string {
	f := ruleTailCause(newCtx(r, Extra{}))
	if len(f) == 0 {
		return ""
	}
	return f[0].Title
}

// ruleTailCause: "where did the p99 go" from phases.tail.
func ruleTailCause(c *ctx) []Finding {
	ph := c.r.Phases
	if ph == nil || ph.Tail == nil || c.total == 0 {
		return nil
	}
	tc := ph.Tail
	t, m := tc.Tail, tc.Typical
	extra := t.LatencyMs - m.LatencyMs
	if t.Requests == 0 || m.Requests == 0 || extra < TailCauseMinMs || t.LatencyMs < TailCauseMinRatio*m.LatencyMs {
		return nil
	}
	parts := tailParts(tc)
	top := parts[0]
	share := math.Min(1, math.Max(0, top.delta()/extra))
	f := Finding{ID: "tail-cause", Severity: Info, score: t.LatencyMs / math.Max(m.LatencyMs, 1e-9),
		Title: fmt.Sprintf("Where the p99 went: %s, %.0f%% of the slowest 1%%'s extra %s", shortLabel(top.key), 100*share, fmtMs(extra))}
	var b strings.Builder
	fmt.Fprintf(&b, "The slowest %s requests (%s and up) averaged %s, typical ones (p40-p60) %s. Of the %s difference: ",
		fmtInt(t.Requests), fmtMs(tc.FromMs), fmtMs(t.LatencyMs), fmtMs(m.LatencyMs), fmtMs(extra))
	var said []string
	for _, p := range parts {
		if d := p.delta(); d >= 0.05*extra && d > 0.001 {
			said = append(said, fmt.Sprintf("%s +%s", p.label, fmtMs(d)))
		}
	}
	if len(said) == 0 {
		said = append(said, fmt.Sprintf("%s +%s", top.label, fmtMs(top.delta())))
	}
	b.WriteString(strings.Join(said, ", "))
	b.WriteString(".")
	if t.NewConns > 0 || m.NewConns > 0 {
		fmt.Fprintf(&b, " %s of the slowest opened a new connection, %s of typical ones.",
			fmtPct(100*float64(t.NewConns)/float64(t.Requests)), fmtPct(100*float64(m.NewConns)/float64(m.Requests)))
	}
	if t.Failed > 0 {
		fmt.Fprintf(&b, " %s of the slowest failed.", fmtInt(t.Failed))
	}
	if cpu := c.clientCPU(); cpu >= TailCauseClientCPU && (top.key == "ttfb" || top.key == "transfer") {
		fmt.Fprintf(&b, " brench used %.0f%% of its CPU, so part of that may be brench reading the response late.", cpu)
	}
	f.Detail = b.String()
	switch top.key {
	case "ttfb":
		f.Next = "The target took the time before answering: profile or trace it during a rerun (GC pauses, locks, a slow query or dependency)."
	case "queue":
		f.Next = fmt.Sprintf("Requests waited for a free sender because the target answered too slowly for this rate: lower --rate (try --rate %d) or find the highest rate that meets your objective with brench find.", niceRate(c.rateOf(c.r.Throughput)*0.8))
	case "connect":
		f.Next = "New connections cost the tail: check the target keeps connections alive, and add --warmup 5s so connections are open before measuring."
	case "transfer":
		f.Next = "Reading the body was slow: large or throttled responses, or brench short of CPU (check the brench CPU line)."
	default:
		f.Next = "The time went before the request was written: waiting for a pooled connection (--max-conns) or brench itself short of CPU."
	}
	return one(f)
}

func shortLabel(key string) string {
	switch key {
	case "ttfb":
		return "server wait"
	case "queue":
		return "queued before sending"
	case "connect":
		return "new connections"
	case "transfer":
		return "reading the body"
	}
	return "before the request was written"
}

// ruleLittle checks Little's law: requests in flight = throughput x mean
// latency. In a closed loop that should equal the workers; far fewer means
// the workers spent the rest of their time inside brench. In a fixed-rate
// run, close to the in-flight cap means the cap will limit a higher rate.
func ruleLittle(c *ctx) []Finding {
	if c.total < MinSamplesP99 || c.r.Throughput <= 0 || c.r.DurationSec < 1 || len(c.cfg.Stages) > 0 {
		return nil
	}
	if c.open {
		st := c.r.ServiceTime
		capN := c.senders()
		if st == nil || st.Avg <= 0 || capN <= 0 || c.dropped() > 0 {
			return nil
		}
		inflight := c.r.Throughput * st.Avg / 1000
		if inflight < LittleCapShare*float64(capN) {
			return nil
		}
		return one(Finding{ID: "littles-law", Severity: Info, score: inflight / float64(capN),
			Title: fmt.Sprintf("Close to the in-flight cap: about %.0f of %d requests in flight", inflight, capN),
			Detail: fmt.Sprintf("By Little's law, requests in flight = throughput x mean service time: %s req/s x %s = %.0f, against a cap of %d. "+
				"A little more latency and brench will drop scheduled %s because every sender is busy.", fmtRate(c.r.Throughput), fmtMs(st.Avg), inflight, capN, SlotNoun(c.r)),
			Next: fmt.Sprintf("Before a higher --rate, raise the cap (--max-in-flight %d).", int(math.Ceil(inflight*2)))})
	}
	// Live controls changed the workers mid-run: there is no one count.
	if c.cfg.Workers <= 0 || c.cfg.RequestsPerSecond > 0 || hasThinkTime(c.cfg) || c.r.Latency.Avg <= 0 || len(c.r.Segments) > 0 {
		return nil
	}
	workers := runningWorkers(c.cfg, c.r.DurationSec)
	inflight := c.r.Throughput * c.r.Latency.Avg / 1000
	busy := inflight / workers
	if busy >= LittleBusyMin || busy <= 0 {
		return nil
	}
	f := Finding{ID: "littles-law", Severity: Warning, Trust: TrustMedium, score: 1 - busy,
		Title: fmt.Sprintf("Workers waited on the target only %.0f%% of the time: brench set the pace", 100*busy),
		Detail: fmt.Sprintf("By Little's law, requests in flight = throughput x mean latency: %s req/s x %s = %.1f on average, but %s. "+
			"The other %.0f%% of the time a worker was inside brench (building the request, reading and recording the response, waiting for a CPU), "+
			"so this throughput is the client's limit, not the target's.", fmtRate(c.r.Throughput), fmtMs(c.r.Latency.Avg), inflight, workersText(workers, c.cfg.Workers), 100*(1-busy)),
		Next: fmt.Sprintf("Measure the target at a fixed rate below this (--rate %d), or spread the load over more machines with --agents.", niceRate(c.rateOf(c.r.Throughput)*0.7))}
	if cpu := c.clientCPU(); cpu > 0 {
		f.Detail += fmt.Sprintf(" brench used %.0f%% of the CPU it may use.", cpu)
	}
	return one(f)
}

// runningWorkers is how many closed-loop workers ran on average over the
// measured window of durSec seconds. A ramp starts worker i at
// ramp*i/workers from the run start (warmup included), so a ramp that
// reaches into the measured window runs fewer than all of them there.
func runningWorkers(cfg models.TestConfig, durSec float64) float64 {
	n := cfg.Workers
	ramp, w := float64(cfg.RampUpSeconds), float64(cfg.WarmupSeconds)
	if ramp <= w || durSec <= 0 {
		return float64(n)
	}
	end := w + durSec
	var sum float64
	for i := 0; i < n; i++ {
		if start := ramp * float64(i) / float64(n); start < end {
			sum += end - math.Max(start, w)
		}
	}
	return sum / durSec
}

// workersText says how many workers ran: "64 workers ran", or "48
// workers ran on average (--ramp)" when a ramp ran fewer.
func workersText(avg float64, all int) string {
	if avg >= float64(all) {
		return fmt.Sprintf("%d workers ran", all)
	}
	return fmt.Sprintf("%.0f workers ran on average (--ramp)", avg)
}

func hasThinkTime(cfg models.TestConfig) bool {
	if cfg.Scenario == nil {
		return false
	}
	for _, s := range cfg.Scenario.Steps {
		if s.ThinkTimeMs > 0 {
			return true
		}
	}
	return false
}

func (c *ctx) clientCPU() float64 {
	if c.x.ClientCPUPct > 0 {
		return c.x.ClientCPUPct
	}
	if env := c.r.Environment; env != nil {
		return env.ClientCPUPct
	}
	return 0
}

// ruleCapacity fits the Universal Scalability Law to a run whose load
// changed (stages or a ramp): one point per second, concurrency from the
// scheduled workers (closed-loop stages) or the requests in flight (fixed
// rate, and a closed-loop --ramp, which records no scheduled workers).
func ruleCapacity(c *ctx) []Finding {
	if c.total == 0 || (len(c.cfg.Stages) == 0 && c.cfg.RampUpSeconds == 0) {
		return nil
	}
	var pts []stats.USLPoint
	for _, iv := range c.r.Intervals {
		if iv.Requests == 0 {
			continue
		}
		n := float64(iv.InFlight)
		if !c.open && iv.Workers > 0 {
			// worker stages: the workers scheduled in the window. A plain
			// --ramp records none; there every worker waits on its request,
			// so the requests in flight are the workers running.
			n = iv.Workers
		}
		if n > 0 {
			pts = append(pts, stats.USLPoint{N: n, X: iv.RPS})
		}
	}
	f, ok := CapacityFinding(pts, "")
	if !ok {
		return nil
	}
	return one(f)
}

// CapacityFinding fits the Universal Scalability Law to measured levels
// (N = requests in flight or workers, X = req/s) and words it; ok is false
// when the fit is refused or poor (fewer than stats.USLMinPoints levels,
// R² under CapacityMinR2) or shows nothing to predict (linear scaling).
// next overrides the finding's next step when not "".
func CapacityFinding(pts []stats.USLPoint, next string) (Finding, bool) {
	u, ok := stats.FitUSL(pts)
	if !ok || u.R2 < CapacityMinR2 {
		return Finding{}, false
	}
	peak := u.PeakN > 0 && u.PeakN <= CapacityMaxExtrapolation*u.MaxN
	// A peak is claimed only from measured data: throughput fell at two
	// or more levels past the best one measured (a fall-off), or held
	// flat over several levels (a plateau). One noisy
	// level (a queue hiccup in an open-loop sweep, whose N is a
	// consequence of the rate) must not make the model say "peaks" at a
	// throughput nobody measured.
	bestN, bestX := measuredBest(pts)
	fell := fallsOff(pts, bestN, bestX)
	if peak && !fell && !plateau(pts, bestX) {
		peak = false
	}
	if !peak && u.Sigma < CapacityMinSigma {
		return Finding{}, false
	}
	f := Finding{ID: "capacity", Severity: Info, score: u.R2}
	model := fmt.Sprintf("A Universal Scalability Law fit over %d load levels (R² %.2f): contention σ = %.3f, coherency κ = %.5f, %s req/s per request in flight at low load.",
		u.Points, u.R2, u.Sigma, u.Kappa, fmtRate(u.Lambda))
	caveat := fmt.Sprintf(" A model of the levels measured (up to %.0f in flight), not a measurement: confirm it with a run near the prediction.", u.MaxN)
	if peak && !fell {
		// Measured past the peak and throughput held: a ceiling, not a cliff.
		f.Title = fmt.Sprintf("Capacity model: throughput stops growing near %.0f in flight, at about %s req/s measured", u.PeakN, fmtRate(bestX))
		f.Detail = model + " Past that point throughput held in the levels measured rather than falling: read it as a ceiling, where more load only adds latency." + caveat
		f.Next = fmt.Sprintf("Keep concurrency near or below %.0f (connection pools, worker counts, --max-in-flight); more adds latency, not throughput.", u.PeakN)
	} else if peak {
		f.Title = fmt.Sprintf("Capacity model: throughput peaks near %.0f in flight at about %s req/s", u.PeakN, fmtRate(u.PeakX))
		f.Detail = model + " Past the peak, more concurrent load makes the whole system slower, not only each request." + caveat
		f.Next = fmt.Sprintf("Keep concurrency below about %.0f (connection pools, worker counts, --max-in-flight) and plan capacity under %s req/s.", u.PeakN, fmtRate(u.PeakX))
	} else {
		ceiling := u.Lambda / u.Sigma
		f.Title = fmt.Sprintf("Capacity model: throughput levels off toward about %s req/s", fmtRate(ceiling))
		f.Detail = model + " Contention (work queueing on something shared) caps throughput; no fall-off was seen in the range measured." + caveat
		f.Next = "More concurrency adds latency, not throughput, near that ceiling: find the highest rate that meets your objective with brench find."
	}
	f.Detail = strings.TrimSpace(f.Detail)
	if next != "" {
		f.Next = next
	}
	return f, true
}

// TailDelta is one part of the time the slowest 1% took, against typical
// requests (see models.TailCause).
type TailDelta struct {
	Key     string  // ttfb, queue, connect, transfer or other
	Short   string  // "server wait", "queued before sending", ...
	Tail    float64 // the slowest 1%'s mean, ms
	Typical float64 // typical requests' mean, ms
}

// TailBreakdown orders the parts of a tail-cause reading by how much more
// the slowest 1% spent on each; ok is false when there is no reading or
// the slowest are too close to typical requests to explain (the
// thresholds of the tail-cause finding).
func TailBreakdown(tc *models.TailCause) (extraMs float64, parts []TailDelta, ok bool) {
	if tc == nil || tc.Tail.Requests == 0 || tc.Typical.Requests == 0 {
		return 0, nil, false
	}
	extraMs = tc.Tail.LatencyMs - tc.Typical.LatencyMs
	if extraMs < TailCauseMinMs || tc.Tail.LatencyMs < TailCauseMinRatio*tc.Typical.LatencyMs {
		return 0, nil, false
	}
	for _, p := range tailParts(tc) {
		parts = append(parts, TailDelta{Key: p.key, Short: shortLabel(p.key), Tail: p.tail, Typical: p.typ})
	}
	return extraMs, parts, true
}

// TailLine is one plain line for reports: "71.4 ms vs 6.07 ms typical:
// server wait +51.8 ms, queued before sending +13.5 ms"; "" when
// TailBreakdown has nothing to say. Parts under 5% of the difference are
// left out.
func TailLine(tc *models.TailCause) string {
	extra, parts, ok := TailBreakdown(tc)
	if !ok {
		return ""
	}
	var said []string
	for _, p := range parts {
		if d := p.Tail - p.Typical; d >= 0.05*extra && d > 0.001 {
			said = append(said, p.Short+" +"+fmtMs(d))
		}
	}
	return fmt.Sprintf("%s vs %s typical: %s", fmtMs(tc.Tail.LatencyMs), fmtMs(tc.Typical.LatencyMs), strings.Join(said, ", "))
}

// measuredBest is the level (N, mean X) with the highest throughput
// measured.
func measuredBest(pts []stats.USLPoint) (n, x float64) {
	for _, l := range levels(pts) {
		if l.X > x {
			n, x = l.N, l.X
		}
	}
	return n, x
}

// fallsOff says whether measured throughput fell past the best level: at
// least CapacityFallLevels levels with more in flight average at least
// CapacityFallShare under the best.
func fallsOff(pts []stats.USLPoint, bestN, bestX float64) bool {
	k := 0
	for _, l := range levels(pts) {
		if l.N > bestN && l.X <= (1-CapacityFallShare)*bestX {
			k++
		}
	}
	return k >= CapacityFallLevels
}

// plateau says whether throughput held near its best over a range of
// load levels (see CapacityPlateauLevels).
func plateau(pts []stats.USLPoint, bestX float64) bool {
	k := 0
	lo, hi := math.Inf(1), 0.0
	for _, l := range levels(pts) {
		if l.X >= (1-CapacityFallShare)*bestX {
			k++
			lo, hi = math.Min(lo, l.N), math.Max(hi, l.N)
		}
	}
	return k >= CapacityPlateauLevels && hi >= CapacityPlateauSpan*lo
}

// levels averages the points per load level (N to 0.1, as stats.FitUSL
// groups them).
func levels(pts []stats.USLPoint) []stats.USLPoint {
	sum := map[float64]float64{}
	cnt := map[float64]int{}
	var keys []float64
	for _, p := range pts {
		if p.N <= 0 || math.IsNaN(p.X) || math.IsInf(p.X, 0) {
			continue
		}
		k := math.Round(p.N*10) / 10
		if cnt[k] == 0 {
			keys = append(keys, k)
		}
		sum[k] += p.X
		cnt[k]++
	}
	sort.Float64s(keys)
	out := make([]stats.USLPoint, len(keys))
	for i, k := range keys {
		out[i] = stats.USLPoint{N: k, X: sum[k] / float64(cnt[k])}
	}
	return out
}
