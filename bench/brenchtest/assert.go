package brenchtest

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/bench"
)

// Assertions report a failure with t.Errorf (the test goes on) and return
// whether they held; the Require forms stop the test with t.Fatalf.

// AssertP99Below checks that the run's p99 latency is below limit.
func AssertP99Below(t testing.TB, r *bench.Result, limit time.Duration) bool {
	t.Helper()
	return latencyBelow(t, r, "p99", limit, t.Errorf)
}

// AssertLatencyBelow checks one latency statistic: "p50", "p90", "p95",
// "p99", "p999", "max" or "mean".
func AssertLatencyBelow(t testing.TB, r *bench.Result, stat string, limit time.Duration) bool {
	t.Helper()
	return latencyBelow(t, r, stat, limit, t.Errorf)
}

// AssertErrorRateBelow checks that the share of failed requests is below
// pct percent: AssertErrorRateBelow(t, r, 1) means under 1%.
func AssertErrorRateBelow(t testing.TB, r *bench.Result, pct float64) bool {
	t.Helper()
	if !usable(t, r, t.Errorf) {
		return false
	}
	if r.Requests > 0 && r.ErrorRate < pct {
		return true
	}
	head := fmt.Sprintf("error rate is %s, want below %s%%", pctText(r), trimFloat(pct))
	if r.Requests == 0 {
		head = fmt.Sprintf("error rate is not measured (no requests), want below %s%%", trimFloat(pct))
	}
	t.Errorf("%s", failure(head, r, "errors"))
	return false
}

// AssertNoErrors checks that every request succeeded.
func AssertNoErrors(t testing.TB, r *bench.Result) bool {
	t.Helper()
	if !usable(t, r, t.Errorf) {
		return false
	}
	if r.Requests > 0 && r.Failed == 0 {
		return true
	}
	head := fmt.Sprintf("%d of %d requests failed (%s), want none", r.Failed, r.Requests, pctText(r))
	if r.Requests == 0 {
		head = "no requests were measured"
	}
	t.Errorf("%s", failure(head, r, "errors"))
	return false
}

// AssertRPSAtLeast checks the measured throughput.
func AssertRPSAtLeast(t testing.TB, r *bench.Result, rps float64) bool {
	t.Helper()
	if !usable(t, r, t.Errorf) {
		return false
	}
	if r.RPS >= rps {
		return true
	}
	t.Errorf("%s", failure(fmt.Sprintf("throughput is %.1f req/s, want at least %s", r.RPS, trimFloat(rps)), r, "rps"))
	return false
}

// AssertChecksPass checks that every response check (brenchtest.Check)
// passed on every request.
func AssertChecksPass(t testing.TB, r *bench.Result) bool {
	t.Helper()
	if !usable(t, r, t.Errorf) {
		return false
	}
	pct, ok := r.ChecksPassRate()
	if !ok {
		t.Errorf("brench: the run has no response checks: add brenchtest.Check(\"status=200\") to Run")
		return false
	}
	if pct == 100 {
		return true
	}
	var failed []string
	for _, c := range r.Checks {
		if c.Fails > 0 {
			failed = append(failed, fmt.Sprintf("%q failed %d of %d", c.Name, c.Fails, c.Passes+c.Fails))
		}
	}
	t.Errorf("%s", failure("response checks failed: "+strings.Join(failed, "; "), r, "checks"))
	return false
}

// AssertSLO evaluates an SLO spec, such as "p99<50ms,errors<1%,rps>=900"
// (the brench run --slo syntax), and reports every check that failed.
func AssertSLO(t testing.TB, r *bench.Result, spec string) bool {
	t.Helper()
	return sloHolds(t, r, spec, t.Errorf)
}

// RequireSLO is AssertSLO that stops the test when the SLO fails.
func RequireSLO(t testing.TB, r *bench.Result, spec string) {
	t.Helper()
	sloHolds(t, r, spec, t.Fatalf)
}

// AssertNoRegression checks that B is not significantly worse than A in a
// comparison, on the named metrics ("p50", "p95", "p99", "p999",
// "throughput", "errorRate"; all of them when none is named).
func AssertNoRegression(t testing.TB, c *bench.Comparison, metrics ...string) bool {
	t.Helper()
	if c == nil {
		t.Errorf("brench: the comparison is nil (did Compare fail?)")
		return false
	}
	want := map[string]bool{}
	for _, m := range metrics {
		if _, ok := c.Metric(m); !ok {
			t.Errorf("brench: the comparison has no metric %q: use one of %s", m, metricNames(c))
			return false
		}
		want[m] = true
	}
	var bad []string
	for _, m := range c.Regressions() {
		if len(want) == 0 || want[m.Name] {
			bad = append(bad, fmt.Sprintf("  %s: %s -> %s %s (x%.2f, 95%% CI %.2f-%.2f, p=%.3g)", m.Name, trimFloat(round(m.A)), trimFloat(round(m.B)), m.Unit, m.Ratio, m.CILow, m.CIHigh, m.P))
		}
	}
	if len(bad) == 0 {
		return true
	}
	var b strings.Builder
	fmt.Fprintf(&b, "brench: B is significantly worse than A\n")
	for _, l := range bad {
		b.WriteString(l + "\n")
	}
	fmt.Fprintf(&b, "  verdict: %s\n", c.Verdict)
	fmt.Fprintf(&b, "  A: %s\n  B: %s", c.A, c.B)
	if RaceEnabled {
		b.WriteString("\n  hint: built with -race, which slows Go code several times over and can magnify a difference")
	}
	t.Errorf("%s", b.String())
	return false
}

func metricNames(c *bench.Comparison) string {
	var n []string
	for _, m := range c.Metrics {
		n = append(n, m.Name)
	}
	return strings.Join(n, ", ")
}

func usable(t testing.TB, r *bench.Result, fail func(string, ...any)) bool {
	t.Helper()
	if r == nil {
		fail("brench: the result is nil (did the run fail?)")
		return false
	}
	return true
}

func latencyBelow(t testing.TB, r *bench.Result, stat string, limit time.Duration, fail func(string, ...any)) bool {
	t.Helper()
	if !usable(t, r, fail) {
		return false
	}
	v, ok := latencyStat(r.Latency, stat)
	if !ok {
		fail("brench: unknown latency statistic %q: use p50, p90, p95, p99, p999, max or mean", stat)
		return false
	}
	if r.Requests > 0 && v < limit {
		return true
	}
	head := fmt.Sprintf("%s is %s, want below %s", statName(stat), bench.FormatLatency(v), bench.FormatLatency(limit))
	if r.Requests == 0 {
		head = fmt.Sprintf("%s is not measured (no requests), want below %s", statName(stat), bench.FormatLatency(limit))
	}
	fail("%s", failure(head, r, "latency"))
	return false
}

func latencyStat(l bench.Latency, stat string) (time.Duration, bool) {
	switch strings.ToLower(stat) {
	case "p50", "median":
		return l.P50, true
	case "p90":
		return l.P90, true
	case "p95":
		return l.P95, true
	case "p99":
		return l.P99, true
	case "p999", "p99.9":
		return l.P999, true
	case "max":
		return l.Max, true
	case "mean", "avg":
		return l.Mean, true
	case "min":
		return l.Min, true
	}
	return 0, false
}

func statName(s string) string {
	switch s = strings.ToLower(s); s {
	case "p999":
		return "p99.9"
	case "avg":
		return "mean"
	}
	return s
}

func sloHolds(t testing.TB, r *bench.Result, spec string, fail func(string, ...any)) bool {
	t.Helper()
	if !usable(t, r, fail) {
		return false
	}
	s, err := r.EvaluateSLO(spec)
	if err != nil {
		fail("brench: %v", err)
		return false
	}
	if s.Pass {
		return true
	}
	var lines []string
	for _, c := range s.Failed() {
		lines = append(lines, c.Text)
	}
	head := fmt.Sprintf("SLO %s failed: %s", s.Spec, strings.Join(lines, "; "))
	fail("%s", failure(head, r, "slo"))
	return false
}

// failure is the full message: the headline, what the run did and why the
// numbers may look the way they do.
func failure(head string, r *bench.Result, kind string) string {
	var b strings.Builder
	b.WriteString("brench: " + head + "\n")
	b.WriteString("  run:     " + runLine(r) + "\n")
	l := r.Latency
	fmt.Fprintf(&b, "  latency: p50 %s  p90 %s  p99 %s  p99.9 %s  max %s",
		bench.FormatLatency(l.P50), bench.FormatLatency(l.P90), bench.FormatLatency(l.P99), bench.FormatLatency(l.P999), bench.FormatLatency(l.Max))
	if top := r.TopErrors(3); len(top) > 0 {
		b.WriteString("\n  errors:  " + strings.Join(top, ", "))
	}
	for _, h := range hints(r, kind) {
		b.WriteString("\n  hint: " + h)
	}
	return b.String()
}

func runLine(r *bench.Result) string {
	s := fmt.Sprintf("%d requests in %s, %.1f req/s", r.Requests, r.Duration.Round(10*time.Millisecond), r.RPS)
	if r.TargetRPS > 0 {
		s += fmt.Sprintf(", open loop at %s req/s", trimFloat(r.TargetRPS))
		if r.CorrectedForCO {
			s += " (queueing counted)"
		}
	} else {
		s += ", closed loop"
	}
	s += fmt.Sprintf(", %d errors", r.Failed)
	if r.Dropped > 0 {
		s += fmt.Sprintf(", %d dropped", r.Dropped)
	}
	if r.Status != "" && r.Status != bench.StatusCompleted {
		s += " [" + r.Status + "]"
	}
	return s
}

// hints explain a failure the numbers alone do not: a race build, a busy
// test process, a tail measured on too few requests.
func hints(r *bench.Result, kind string) []string {
	var out []string
	latency := kind == "latency" || kind == "slo"
	if RaceEnabled && (latency || kind == "rps") {
		out = append(out, "built with -race, which slows Go code several times over: use a looser limit when brenchtest.RaceEnabled")
	}
	if r.ClientCPU >= 85 && (latency || kind == "rps") {
		out = append(out, fmt.Sprintf("the test process was %.0f%% busy: load and server share it, so the run may measure the machine, not the handler (lower Rate or Concurrency, or set GOMAXPROCS)", r.ClientCPU))
	}
	if latency && r.Requests > 0 && r.Requests < 1000 {
		out = append(out, fmt.Sprintf("only %d requests: the tail rests on a handful of them; run longer (brenchtest.Duration) for a steadier p99", r.Requests))
	}
	if latency && r.TargetRPS == 0 && r.Requests > 0 {
		out = append(out, "closed loop: latency leaves out queueing; brenchtest.Rate(N) runs an open loop that counts it")
	}
	if r.Dropped > 0 {
		out = append(out, fmt.Sprintf("%d arrivals were dropped at the in-flight cap: the handler could not keep up with the rate (raise Concurrency to queue them instead)", r.Dropped))
	}
	if latency && r.Failed > 0 && r.Errors["timeout"] > 0 {
		out = append(out, "timeouts count at the timeout length and set the tail; fix the errors first")
	}
	if r.Status == bench.StatusCancelled {
		out = append(out, "the run was cut short (test deadline or cancelled context): its numbers cover part of the window")
	}
	if os.Getenv(ReportDirEnv) == "" {
		out = append(out, "set "+ReportDirEnv+"=DIR to keep the full JSON report of a failing test")
	}
	return out
}

func pctText(r *bench.Result) string {
	return trimFloat(round(r.ErrorRate)) + "%"
}

func round(v float64) float64 {
	switch {
	case v >= 100:
		return float64(int64(v*10+0.5)) / 10
	default:
		return float64(int64(v*100+0.5)) / 100
	}
}

func trimFloat(v float64) string {
	s := fmt.Sprintf("%.3f", v)
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}
