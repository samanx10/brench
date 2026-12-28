// Package insights reads a brench result and says, in plain words, what
// happened, whether the numbers can be trusted and what to do next.
//
// Everything here is a pure function of a models.FinalResult (or a
// models.Comparison, or a few live counters): no clock, no I/O, so the
// terminal report, the HTML and Markdown reports, the web UI and the MCP
// server can all show the same findings. The rules only restate what the
// result's own numbers show; every threshold is a named constant below and
// documented in docs/guide/reading-results.md.
package insights

import (
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

// Severity ranks a finding.
type Severity int

const (
	// Info is context worth knowing; nothing is wrong.
	Info Severity = iota + 1
	// Warning means the result is real but something limits it or needs a look.
	Warning
	// Critical means fix this before reading the rest of the report.
	Critical
)

func (s Severity) String() string {
	switch s {
	case Critical:
		return "critical"
	case Warning:
		return "warning"
	case Info:
		return "info"
	}
	return ""
}

// MarshalText writes the severity as "info", "warning" or "critical".
func (s Severity) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText reads "info", "warning" or "critical".
func (s *Severity) UnmarshalText(b []byte) error {
	switch string(b) {
	case "critical":
		*s = Critical
	case "warning":
		*s = Warning
	default:
		*s = Info
	}
	return nil
}

// Trust says how far a result's headline numbers can be relied on.
type Trust string

const (
	TrustHigh   Trust = "high"   // measured well; read the numbers as they are
	TrustMedium Trust = "medium" // real numbers with a caveat (short run, warm-up, rate missed, ...)
	TrustLow    Trust = "low"    // do not quote the latency until the cause is fixed
)

func (t Trust) rank() int {
	switch t {
	case TrustLow:
		return 0
	case TrustMedium:
		return 1
	}
	return 2
}

// Finding is one thing a result shows.
type Finding struct {
	// ID is a stable rule name: errors, timeouts, rate-missed, queueing,
	// stall, tail, tail-cause, client-bottleneck, timer-jitter, littles-law, saturation, workers, capacity, connection-churn, warm-up,
	// server-timing, traces,
	// short-run, few-samples, closed-loop, assertions, slo, baseline, trend, run-failed,
	// cancelled, partial, no-requests, healthy.
	ID       string   `json:"id"`
	Severity Severity `json:"severity"`
	// Title is one line (under ~70 characters where the numbers allow).
	Title string `json:"title"`
	// Detail explains the numbers behind the title in a sentence or two.
	Detail string `json:"detail,omitempty"`
	// Next is one concrete next step, often a brench command or flag.
	Next string `json:"next,omitempty"`
	// Trust is the most this finding lets the result be trusted ("" = no limit).
	Trust Trust `json:"trust,omitempty"`

	score float64 // rank within a severity: larger first
	// direct: measured evidence of the cause (client CPU). Among findings
	// with the same ID a direct one is kept, with the highest score of
	// them, over ones inferred from timing.
	direct bool
}

// Report is the reading of one run.
type Report struct {
	// Verdict is one sentence: the run's headline in plain words.
	Verdict string `json:"verdict"`
	// Trust is the lowest trust any finding allows.
	Trust Trust `json:"trust"`
	// TrustWhy names what lowered the trust ("" when high).
	TrustWhy string `json:"trustWhy,omitempty"`
	// Findings, most important first.
	Findings []Finding `json:"findings"`
	// Next is the most important next step (the first finding's Next).
	Next string `json:"next,omitempty"`
}

// preferDirect drops findings that share an ID with a direct one (see
// Finding.direct); the direct one takes their highest score, so it ranks
// where the strongest of them would have.
func preferDirect(fs []Finding) {
	best := map[string]float64{}
	has := map[string]bool{}
	for _, f := range fs {
		best[f.ID] = max(best[f.ID], f.score)
		has[f.ID] = has[f.ID] || f.direct
	}
	for i := range fs {
		if !has[fs[i].ID] {
			continue
		}
		if fs[i].direct {
			fs[i].score = best[fs[i].ID]
		} else {
			fs[i].ID = "" // dropped below
		}
	}
}

// Top returns at most n findings, most important first.
func (r Report) Top(n int) []Finding {
	if n >= len(r.Findings) || n < 0 {
		return r.Findings
	}
	return r.Findings[:n]
}

// Extra carries measurements a result does not hold yet. Zero values mean
// unknown and turn the rules that need them off.
type Extra struct {
	// ClientCPUPct is the load generator's CPU use during the run, 0-100 of
	// the CPUs it may use. 0: read environment.clientCpuPct (and the
	// agents') from the result.
	ClientCPUPct float64
	// History holds earlier runs (any targets; brench serve passes its
	// history). The trend rule reads the ones of this run's target and load
	// shape; none: no trend finding.
	History []models.FinalResult
}

// Analyze reads a run.
func Analyze(r models.FinalResult) Report { return AnalyzeWith(r, Extra{}) }

// AnalyzeWith reads a run with extra measurements.
func AnalyzeWith(r models.FinalResult, x Extra) Report {
	c := newCtx(r, x)
	var fs []Finding
	for _, rule := range rules {
		for _, f := range rule(c) {
			f.Title = c.w.Say(f.Title)
			f.Detail = c.w.Say(f.Detail)
			f.Next = c.w.Say(f.Next)
			fs = append(fs, f)
		}
	}
	if !hasAtLeast(fs, Warning) && c.total > 0 && r.Test.Status != models.StatusFailed {
		fs = append(fs, healthy(c))
	}
	preferDirect(fs)
	order := map[string]int{}
	for i, id := range ruleOrder {
		order[id] = i
	}
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].Severity != fs[j].Severity {
			return fs[i].Severity > fs[j].Severity
		}
		if fs[i].score != fs[j].score {
			return fs[i].score > fs[j].score
		}
		return order[fs[i].ID] < order[fs[j].ID]
	})
	// One finding per rule: the first (most important) of a repeated ID wins.
	seen := map[string]bool{}
	kept := fs[:0]
	for _, f := range fs {
		if f.ID != "" && !seen[f.ID] {
			seen[f.ID] = true
			kept = append(kept, f)
		}
	}
	fs = kept
	rep := Report{Findings: fs, Trust: TrustHigh}
	for _, f := range fs {
		if f.Trust != "" && f.Trust.rank() < rep.Trust.rank() {
			rep.Trust = f.Trust
			rep.TrustWhy = c.w.Say(trustReason(f))
		}
	}
	for _, f := range fs {
		if f.Next != "" {
			rep.Next = f.Next
			break
		}
	}
	rep.Verdict = verdict(c, fs)
	return rep
}

// ruleOrder breaks ties between findings of the same severity and score.
var ruleOrder = []string{
	"no-requests", "run-failed", "errors", "timeouts", "assertions", "slo", "baseline", "trend", "partial", "rate-missed",
	"client-bottleneck", "littles-law", "queueing", "stall", "target-queue", "saturation", "workers", "tail", "tail-cause", "capacity", "connection-churn",
	"few-samples", "timer-jitter", "warm-up", "short-run", "cancelled", "closed-loop", "insecure-tls", "healthy",
}

func hasAtLeast(fs []Finding, s Severity) bool {
	for _, f := range fs {
		if f.Severity >= s {
			return true
		}
	}
	return false
}

// trustReason is a short noun phrase for "trust: low (…)".
func trustReason(f Finding) string {
	switch f.ID {
	case "errors":
		return "many requests failed"
	case "timeouts":
		return "requests timed out"
	case "few-samples":
		return "too few samples"
	case "short-run":
		return "short run"
	case "warm-up":
		return "slow first seconds counted"
	case "rate-missed":
		return "target rate not reached"
	case "client-bottleneck", "littles-law":
		return "the load generator was the bottleneck"
	case "run-failed":
		return "the run failed"
	case "cancelled":
		return "stopped early"
	case "partial":
		return "agents missing"
	case "no-requests":
		return "nothing measured"
	case "slo":
		return "the SLO was missed"
	case "baseline":
		return "regressed against the baseline"
	case "trend":
		return "worse than the runs before it"
	}
	return f.ID
}

func verdict(c *ctx, fs []Finding) string {
	if c.total == 0 {
		return c.w.Say("No requests completed, so there is nothing to judge.")
	}
	if len(fs) > 0 && fs[0].Severity >= Warning {
		return sentence(fs[0].Title)
	}
	head := c.w.Say(fmtRate(c.r.Throughput) + " req/s at p99 " + fmtMs(c.r.Latency.P99))
	if c.failed == 0 {
		head += " with no failures"
	} else {
		head += ", " + fmtPct(c.errPct) + " failed"
	}
	return head + "."
}

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "!") {
		return s
	}
	return s + "."
}

// ctx holds what every rule needs, computed once.
type ctx struct {
	r      models.FinalResult
	x      Extra
	w      protowords.Words
	cfg    models.TestConfig
	open   bool // constant-rate: latency corrected from the intended send
	total  int64
	failed int64
	errPct float64
	count  int64 // records in the latency histogram
	target float64
	share  float64 // slotShare: requests per --rate unit
}

func newCtx(r models.FinalResult, x Extra) *ctx {
	c := &ctx{r: r, x: x, cfg: r.Test.Config, w: protowords.Of(r.Test.Config, r.Environment, r.Stream)}
	c.total = r.Metrics.TotalRequests
	c.failed = r.Metrics.FailedRequests
	if c.total > 0 {
		c.errPct = 100 * float64(c.failed) / float64(c.total)
	}
	c.count = r.Latency.Count
	if c.count == 0 {
		c.count = c.total
	}
	exec := c.cfg.Executor
	if r.Omission != nil && r.Omission.Executor != "" {
		exec = r.Omission.Executor
	}
	if exec == "" && c.cfg.RequestsPerSecond > 0 {
		exec = models.ExecutorConstantRate
	}
	c.open = exec == models.ExecutorConstantRate
	c.share = slotShare(r)
	c.target = r.TargetRPS
	if c.target == 0 && c.open {
		c.target = float64(c.cfg.RequestsPerSecond)
	}
	return c
}

// RateThroughput is a run's throughput in the units of --rate: requests per
// second for a plain run, but iterations per second for a sequence
// scenario (--rate schedules iterations, and each sends every step), and
// without once steps' set-ups (they take no slot). A --rate suggested from
// a run must start from this, or a 3-step sequence suggests 3x the rate
// it reached.
func RateThroughput(r models.FinalResult) float64 {
	return r.Throughput * slotShare(r)
}

// slotShare is the share of a run's requests that took a slot of --rate
// (or, closed loop, started an iteration).
func slotShare(r models.FinalResult) float64 {
	sc := r.Test.Config.Scenario
	total := r.Metrics.TotalRequests
	if sc == nil || total <= 0 || len(r.Steps) != len(sc.Steps) {
		return 1
	}
	var slotted int64
	if sc.Mode == models.ScenarioSequence {
		for i, st := range sc.Steps {
			if !st.Once {
				slotted = r.Steps[i].Requests // the first step of every iteration
				break
			}
		}
	} else {
		slotted = total
		for i, st := range sc.Steps {
			if st.Once {
				slotted -= r.Steps[i].Requests
			}
		}
	}
	if slotted <= 0 || slotted > total {
		return 1
	}
	return float64(slotted) / float64(total)
}

// rateOf turns requests per second of this run into --rate units.
func (c *ctx) rateOf(reqPerSec float64) float64 { return reqPerSec * c.share }

// rateUnit names what --rate counts in this run.
func (c *ctx) rateUnit() string { return RateUnit(c.r) }

// RateUnit names what --rate counts in a run: "iterations/s" in a sequence
// scenario of more than one step, else "req/s".
func RateUnit(r models.FinalResult) string {
	if countsIterations(r.Test.Config) {
		return "iterations/s"
	}
	return "req/s"
}

// SlotNoun names what one slot of --rate sends in a run, plural: the
// "scheduled requests" (or iterations, in a sequence scenario) that a full
// sender pool drops.
func SlotNoun(r models.FinalResult) string {
	if countsIterations(r.Test.Config) {
		return "iterations"
	}
	return "requests"
}

func countsIterations(cfg models.TestConfig) bool {
	sc := cfg.Scenario
	return sc != nil && sc.Mode == models.ScenarioSequence && len(sc.Steps) > 1
}

// senders is how many requests could be in flight at once.
func (c *ctx) senders() int {
	if c.open {
		if c.cfg.MaxInFlight > 0 {
			return c.cfg.MaxInFlight
		}
		if c.cfg.Workers > 0 {
			return c.cfg.Workers
		}
		return 1000
	}
	return c.cfg.Workers
}

func (c *ctx) statusCodes() map[int]int64 {
	if len(c.r.StatusCodes) > 0 {
		return c.r.StatusCodes
	}
	return c.r.Metrics.StatusCodes
}

func (c *ctx) errors() map[string]int64 {
	if len(c.r.Errors) > 0 {
		return c.r.Errors
	}
	return c.r.Metrics.Errors
}

func wordsFor(cfg models.TestConfig, env *models.Environment) protowords.Words {
	return protowords.Of(cfg, env, nil)
}
