// Package find searches for the highest fixed request rate a target
// sustains while meeting an SLO (brench find): short constant-rate probes
// that double from a start rate until the SLO breaks, then a binary search
// between the last rate that passed and the first that failed.
//
// Search is a pure function of its probe callback, so the search logic,
// the verdict and the stop rules are tested without a network.
package find

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
	"github.com/samanx10/brench/internal/stats"
)

// Status of a search.
const (
	StatusFound         = "found"          // a passing rate with a failing one above it, within the precision
	StatusAtMax         = "at-max"         // every rate up to --max passed
	StatusNone          = "none"           // no rate passed, down to 1 req/s
	StatusClientLimited = "client-limited" // brench, not the target, failed a step
	StatusFailed        = "failed"         // a probe could not run, or every request failed
	StatusCancelled     = "cancelled"      // stopped by the user
	StatusStepLimit     = "step-limit"     // MaxSteps probes without reaching the precision
)

// Defaults and limits.
const (
	DefaultStart     = 50
	DefaultPrecision = 0.05
	DefaultMaxSteps  = 20
	// RateReachedShare: a step whose throughput is under this share of its
	// rate fails, whatever the SLO says: the rate was not sustained.
	RateReachedShare = 0.95
	// HardErrorPct: at or above this share of failed requests the search
	// stops: the target is down or refusing, not slow.
	HardErrorPct = 50.0
	// ClientCPUBusyPct: brench above this CPU share on a step is named.
	ClientCPUBusyPct = insights.ClientCPUWarnPct
)

// Options configure a search.
type Options struct {
	Start, Max int     // first rate and the highest rate tried, req/s
	Precision  float64 // stop when (first fail - last pass) / last pass <= Precision
	MaxSteps   int
	SLO        []slo.Check
	// MinRate is the lowest rate a step may run at (default 1): with
	// --agents every agent needs at least 1 req/s of its own.
	MinRate int
}

// Validate fills defaults and checks the options.
func (o *Options) Validate() error {
	if o.Start == 0 {
		o.Start = DefaultStart
	}
	if o.Precision == 0 {
		o.Precision = DefaultPrecision
	}
	if o.MaxSteps == 0 {
		o.MaxSteps = DefaultMaxSteps
	}
	if o.MinRate < 1 {
		o.MinRate = 1
	}
	switch {
	case len(o.SLO) == 0:
		return errors.New("--slo is required: the objective each rate must meet, for example --slo 'p99<200ms,error-rate<1%'")
	case o.Start < 1:
		return errors.New("--start must be at least 1 request per second")
	case o.Start < o.MinRate:
		return fmt.Errorf("--start %d is below %d req/s, the lowest rate %d agents can share (each sends at least 1 req/s): raise --start", o.Start, o.MinRate, o.MinRate)
	case o.Max < o.Start:
		return fmt.Errorf("--max %d is below --start %d: raise --max or lower --start", o.Max, o.Start)
	case o.Precision < 0.01 || o.Precision > 0.5:
		return errors.New("--precision must be between 1% and 50% (for example 5%)")
	case o.MaxSteps < 3 || o.MaxSteps > 50:
		return errors.New("--max-steps must be 3-50")
	}
	for _, c := range o.SLO {
		switch c.Metric {
		case "rps", "requests", "failed", "dropped":
			return fmt.Errorf("--slo %s: find sets the rate and the length of every step itself; use latency, error-rate, success-rate or checks", c)
		}
	}
	return nil
}

// Step is one probe at a fixed rate.
type Step struct {
	N        int     `json:"n"` // 1-based
	Rate     int     `json:"rate"`
	Achieved float64 `json:"achievedRps"`
	Requests int64   `json:"requests"`
	P50Ms    float64 `json:"p50Ms"`
	P99Ms    float64 `json:"p99Ms"`
	ErrorPct float64 `json:"errorPct"`
	// InFlight is requests in flight by Little's law: throughput x mean
	// service time (the concurrency the capacity model fits).
	InFlight     float64           `json:"inFlight"`
	ClientCPUPct float64           `json:"clientCpuPct,omitempty"`
	Pass         bool              `json:"pass"`
	Checks       []models.SLOCheck `json:"checks"`
	// Why: for a failed step, what missed ("p99 410ms (want < 200ms)");
	// Cause: the reading of the step (the top warning of its findings, or
	// where its p99 went).
	Why           string `json:"why,omitempty"`
	Cause         string `json:"cause,omitempty"`
	ClientLimited bool   `json:"clientLimited,omitempty"`
	// Repeated: brench itself limited this step, so the same rate ran once
	// more (the next step) before the search believed it; the step is
	// kept for the record and judges nothing.
	Repeated bool `json:"repeated,omitempty"`
}

// Result of a search (brench find -o json).
type Result struct {
	URL         string  `json:"url"`
	SLO         string  `json:"slo"`
	Start       int     `json:"start"`
	Max         int     `json:"max"`
	StepSeconds int     `json:"stepSeconds"`
	WarmupSec   int     `json:"warmupSeconds"`
	Precision   float64 `json:"precision"`
	Status      string  `json:"status"`
	// Sustains is the highest rate that passed (0: none); Best and Fail
	// the passing step and the lowest failing step above it.
	Sustains int               `json:"sustainsRps"`
	Best     *Step             `json:"best,omitempty"`
	Fail     *Step             `json:"fail,omitempty"`
	Steps    []Step            `json:"steps"`
	Verdict  string            `json:"verdict"`
	Caveats  []string          `json:"caveats,omitempty"`
	Capacity *insights.Finding `json:"capacity,omitempty"`
	Error    string            `json:"error,omitempty"`
	// Environment of the last step (brench version, OS, CPUs).
	Environment *models.Environment `json:"environment,omitempty"`
	// Agents is how many agents sent every step (--agents); 0: this machine.
	Agents int `json:"agents,omitempty"`
	// RateUnit is what the rates count: "req/s", or "iterations/s" for a
	// sequence scenario (each iteration sends every step). Rates,
	// achievedRps and sustainsRps are in this unit.
	RateUnit string `json:"rateUnit,omitempty"`
}

// unit is r.RateUnit, req/s when unset (older results).
func (r Result) unit() string {
	if r.RateUnit == "" {
		return "req/s"
	}
	return r.RateUnit
}

// Probe runs one fixed-rate step and returns its result. An error means
// the step could not run at all (the search stops, StatusFailed).
type Probe func(ctx context.Context, rate int) (models.FinalResult, error)

// Search runs probes until it brackets the highest passing rate within
// the precision. progress, when set, sees every step as it finishes.
func Search(ctx context.Context, o Options, probe Probe, progress func(Step)) Result {
	res := Result{SLO: slo.Spec(o.SLO), Start: o.Start, Max: o.Max, Precision: o.Precision, Steps: []Step{}}
	rate := o.Start
	lastPass, firstFail := 0, 0
	var bestIdx, failIdx = -1, -1
	tried := map[int]bool{}
	repeated := map[int]bool{}
	for len(res.Steps) < o.MaxSteps {
		if ctx.Err() != nil {
			res.Status = StatusCancelled
			break
		}
		fr, err := probe(ctx, rate)
		if ctx.Err() != nil || fr.Test.Status == models.StatusCancelled {
			res.Status = StatusCancelled
			break
		}
		if err != nil || fr.Test.Status == models.StatusFailed {
			res.Status = StatusFailed
			res.Error = fr.Test.Error
			if err != nil {
				res.Error = err.Error()
			}
			break
		}
		tried[rate] = true
		res.Environment = fr.Environment
		res.RateUnit = insights.RateUnit(fr)
		st := readStep(len(res.Steps)+1, rate, fr, o.SLO)
		res.Steps = append(res.Steps, st)
		if progress != nil {
			progress(st)
		}
		if fr.Metrics.TotalRequests == 0 || st.ErrorPct >= HardErrorPct {
			// The target is down or refusing: no rate above helps, and
			// halving would only hammer it longer.
			if lastPass == 0 {
				res.Status = StatusFailed
				res.Error = st.Why
			} else {
				failIdx = len(res.Steps) - 1
				res.Status = StatusFound
			}
			break
		}
		if st.ClientLimited && !st.Pass && !repeated[rate] && len(res.Steps) < o.MaxSteps {
			// One busy moment on this machine (another program, a timer
			// woken late) should not end the search: run the rate again.
			repeated[rate] = true
			res.Steps[len(res.Steps)-1].Repeated = true
			continue
		}
		if st.Pass {
			lastPass, bestIdx = rate, len(res.Steps)-1
		} else {
			firstFail, failIdx = rate, len(res.Steps)-1
			if st.ClientLimited {
				res.Status = StatusClientLimited
				break
			}
		}
		next := 0
		switch {
		case firstFail == 0 && rate >= o.Max:
			res.Status = StatusAtMax
		case firstFail == 0:
			next = min(rate*2, o.Max)
		case lastPass == 0:
			if rate <= max(o.MinRate, 1) {
				res.Status = StatusNone
				break
			}
			next = max(rate/2, o.MinRate, 1)
		default:
			if float64(firstFail-lastPass)/float64(lastPass) <= o.Precision || firstFail-lastPass <= 1 {
				res.Status = StatusFound
				break
			}
			next = (lastPass + firstFail) / 2
		}
		if res.Status != "" {
			break
		}
		if tried[next] {
			res.Status = StatusFound
			break
		}
		rate = next
	}
	if res.Status == "" {
		res.Status = StatusStepLimit
	}
	if bestIdx >= 0 {
		b := res.Steps[bestIdx]
		res.Best, res.Sustains = &b, b.Rate
	}
	if failIdx >= 0 {
		f := res.Steps[failIdx]
		res.Fail = &f
	}
	if res.Status == StatusNone && res.Best != nil {
		res.Status = StatusFound
	}
	res.Capacity = capacity(res.Steps)
	res.Verdict = verdict(res)
	res.Caveats = Caveats(res)
	return res
}

// readStep judges one probe.
func readStep(n, rate int, fr models.FinalResult, checks []slo.Check) Step {
	// reached in --rate's units: iterations/s in a sequence scenario
	st := Step{N: n, Rate: rate, Achieved: insights.RateThroughput(fr), Requests: fr.Metrics.TotalRequests,
		P50Ms: fr.Latency.P50, P99Ms: fr.Latency.P99}
	if fr.Metrics.TotalRequests > 0 {
		st.ErrorPct = round(100*float64(fr.Metrics.FailedRequests)/float64(fr.Metrics.TotalRequests), 3)
	}
	svc := fr.Latency.Avg
	if fr.ServiceTime != nil && fr.ServiceTime.Avg > 0 {
		svc = fr.ServiceTime.Avg
	}
	st.InFlight = round(fr.Throughput*svc/1000, 2)
	if env := fr.Environment; env != nil {
		st.ClientCPUPct = env.ClientCPUPct
		for _, a := range env.Agents { // --agents: the busiest agent
			st.ClientCPUPct = max(st.ClientCPUPct, a.ClientCPUPct)
		}
	}
	res := slo.Evaluate(checks, fr)
	st.Checks = res.Checks
	st.Pass = res.Pass
	var miss []string
	for _, c := range res.Checks {
		if !c.Pass {
			miss = append(miss, whyMissed(c))
		}
	}
	if st.Achieved < RateReachedShare*float64(rate) {
		st.Pass = false
		miss = append(miss, fmt.Sprintf("reached %s of %d %s", fmtRate(st.Achieved), rate, insights.RateUnit(fr)))
	}
	st.Why = strings.Join(miss, ", ")
	rep := insights.Analyze(fr)
	st.Cause = cause(rep, fr)
	for _, f := range rep.Findings {
		if f.ID == "client-bottleneck" && f.Severity >= insights.Warning && !st.Pass {
			st.ClientLimited = true
			st.Cause = strings.TrimSuffix(f.Title, ".")
		}
	}
	return st
}

// whyMissed says how a check missed: "p99 was 410 ms (want < 200 ms)".
func whyMissed(c models.SLOCheck) string {
	if !c.Measured {
		return slo.Describe(c)
	}
	val := func(v float64) string {
		switch c.Unit {
		case "ms":
			return fmtMs(v)
		case "%":
			return fmtPct(v)
		}
		return strconv.FormatFloat(v, 'f', -1, 64) + slo.ShowUnit(c.Unit)
	}
	return fmt.Sprintf("%s was %s (want %s %s)", c.Metric, val(c.Actual), c.Op, val(c.Threshold))
}

// cause is the step's reading in a few words: the first warning or
// critical finding that explains slowness or failure, else where its p99
// went.
func cause(rep insights.Report, fr models.FinalResult) string {
	skip := map[string]bool{"slo": true, "short-run": true, "few-samples": true, "warm-up": true, "closed-loop": true, "assertions": true, "healthy": true, "cancelled": true}
	for _, f := range rep.Findings {
		if f.Severity >= insights.Warning && !skip[f.ID] {
			return strings.TrimSuffix(f.Title, ".")
		}
	}
	if t := insights.TailCause(fr); t != "" {
		return t
	}
	// Too few requests for the tail reading: say which side the time was on.
	p99 := fr.Latency.P99
	if ph := fr.Phases; ph != nil && ph.TTFB.Count > 0 && p99 > 0 && ph.TTFB.P99 >= 0.5*p99 {
		return "the target answered slowly: first byte p99 " + fmtMs(ph.TTFB.P99)
	}
	if om := fr.Omission; om != nil && p99 > 0 && om.MaxQueueDelayMs >= 0.5*p99 {
		return "requests waited to be sent: longest wait " + fmtMs(om.MaxQueueDelayMs)
	}
	return ""
}

func capacity(steps []Step) *insights.Finding {
	var pts []stats.USLPoint
	for _, s := range steps {
		if s.InFlight > 0 && s.Achieved > 0 && !s.ClientLimited && !s.Repeated {
			pts = append(pts, stats.USLPoint{N: s.InFlight, X: s.Achieved})
		}
	}
	f, ok := insights.CapacityFinding(pts, "")
	if !ok {
		return nil
	}
	return &f
}

func verdict(r Result) string {
	u := r.unit()
	b, f := r.Best, r.Fail
	at := func(s *Step) string {
		return fmt.Sprintf("%s %s at p99 %s", fmtInt(s.Rate), u, fmtMs(s.P99Ms))
	}
	because := func(s *Step) string {
		out := s.Why
		if s.Cause != "" {
			out += "; " + lowerFirst(s.Cause)
		}
		return out
	}
	switch r.Status {
	case StatusFound:
		return fmt.Sprintf("Sustains %s; at %s %s %s.", at(b), fmtInt(f.Rate), u, because(f))
	case StatusStepLimit:
		if b == nil {
			return fmt.Sprintf("No rate met the SLO in %d steps; the last failed at %s %s: %s.", len(r.Steps), fmtInt(f.Rate), u, because(f))
		}
		s := fmt.Sprintf("Sustains at least %s (stopped after %d steps", at(b), len(r.Steps))
		if f != nil {
			s += fmt.Sprintf("; %s %s failed: %s", fmtInt(f.Rate), u, because(f))
		}
		return s + ")."
	case StatusAtMax:
		return fmt.Sprintf("Sustains at least %s: every rate up to --max %s passed; raise --max to look higher.", at(b), fmtInt(r.Max))
	case StatusNone:
		return fmt.Sprintf("No rate met the SLO, down to %s %s: %s.", fmtInt(f.Rate), u, because(f))
	case StatusClientLimited:
		lim := fmt.Sprintf("at %s %s brench itself was the limit (%s)", fmtInt(f.Rate), u, lowerFirst(f.Cause))
		if b == nil {
			return "No verdict: " + lim + ", so the target's limit is unknown."
		}
		return fmt.Sprintf("Sustains at least %s; %s, so the target's limit is above what this machine can send.", at(b), lim)
	case StatusCancelled:
		if b != nil {
			return fmt.Sprintf("Stopped early: %s passed so far.", at(b))
		}
		return "Stopped early, before any rate passed."
	case StatusFailed:
		if b != nil && f != nil {
			return fmt.Sprintf("Sustains %s; at %s %s %s, so the search stopped.", at(b), fmtInt(f.Rate), u, because(f))
		}
		if r.Error != "" {
			return "The search stopped: " + r.Error + "."
		}
		return "The search stopped: the first step could not run."
	}
	return ""
}

// Caveats are the honest limits of a search: brench's CPU when it was busy, and
// what one client machine and short steps cannot show.
func Caveats(r Result) []string {
	var out []string
	if len(r.Steps) == 0 {
		return nil
	}
	var busy *Step
	for i := range r.Steps {
		if r.Steps[i].ClientCPUPct > ClientCPUBusyPct && (busy == nil || r.Steps[i].ClientCPUPct > busy.ClientCPUPct) {
			busy = &r.Steps[i]
		}
	}
	who, run := "One client machine", ""
	if r.Agents > 0 {
		who, run = strings.TrimPrefix(fromAgents(r), " · from "), " with the same --agents"
		who = strings.ToUpper(who[:1]) + who[1:]
	}
	if busy != nil {
		where := "this machine"
		if r.Agents > 0 {
			where = "the busiest agent"
		}
		out = append(out, fmt.Sprintf("brench used %.0f%% of its CPU at %s %s: near that rate %s, not the target, may set the limit.", busy.ClientCPUPct, fmtInt(busy.Rate), r.unit(), where))
	}
	note := fmt.Sprintf("%s, %d s per step after %d s of warmup: a rate passing a short step may still fail over hours (memory, GC, caches filling).",
		who, r.StepSeconds, r.WarmupSec)
	if r.Sustains > 0 {
		// nothing passed: there is no rate to confirm (it read --rate 1)
		note += fmt.Sprintf(" Confirm the verdict with a longer run: brench run URL --rate %d -d 5m --slo '%s'%s.", r.Sustains, r.SLO, run)
	}
	out = append(out, note)
	return out
}

func lowerFirst(s string) string {
	if s == "" || strings.HasPrefix(s, "brench") {
		return s
	}
	if len(s) > 1 && s[1] >= 'A' && s[1] <= 'Z' { // an acronym: TLS, p99 stays
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func round(v float64, d int) float64 {
	p := math.Pow(10, float64(d))
	return math.Round(v*p) / p
}
