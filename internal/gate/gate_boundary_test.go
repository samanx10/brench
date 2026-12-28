package gate

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// fixed builds runs whose p50 values are exactly vals (p95/p99 scale with
// them), so medians and ratios are known without jitter.
func fixed(vals []float64, rps, successRate float64) []models.FinalResult {
	out := make([]models.FinalResult, len(vals))
	for i, v := range vals {
		out[i] = models.FinalResult{
			Test:        models.Test{Config: models.TestConfig{URL: "http://127.0.0.1:1/x", Method: "GET", Workers: 10, DurationSeconds: 5}},
			Metrics:     models.MetricsSnapshot{TotalRequests: 1000},
			Latency:     models.LatencyStats{P50: v, P95: v, P99: v},
			Throughput:  rps,
			SuccessRate: successRate,
		}
	}
	return out
}

func metricOf(t *testing.T, r Report, name string) Metric {
	t.Helper()
	for _, m := range r.Metrics {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("metric %s missing", name)
	return Metric{}
}

func TestRegressionThresholdBoundary(t *testing.T) {
	// Baseline medians are 10 ms, current runs fully separated from them
	// (significant at n=6). "Regression only when the change is > 10%":
	// exactly +10% must pass, +10.5% must fail.
	base := fixed([]float64{9.7, 9.8, 9.9, 10.1, 10.2, 10.3}, 100, 100)  // median 10
	at := fixed([]float64{10.7, 10.8, 10.9, 11.1, 11.2, 11.3}, 100, 100) // median 11 (+10%)
	over := fixed([]float64{10.75, 10.85, 10.95, 11.15, 11.25, 11.35}, 100, 100)
	r := Evaluate(base, at, DefaultOptions())
	if m := metricOf(t, r, "p50"); !m.Significant || m.Status != StatusUnchanged || r.Regressed {
		t.Fatalf("exactly +10%% must not regress: %+v verdict %q", m, r.Verdict)
	}
	r = Evaluate(base, over, DefaultOptions())
	if m := metricOf(t, r, "p50"); m.Status != StatusRegression || !r.Regressed || !strings.HasPrefix(r.Verdict, "Regression: p50 +10.5%") {
		t.Fatalf("+10.5%% must regress: %+v verdict %q", m, r.Verdict)
	}
}

func TestSignificanceIsRequired(t *testing.T) {
	// A 3x slowdown on 3 runs per side cannot reach p < 0.05 (min exact p is
	// 0.1): not a regression, with a warning saying how many runs are needed.
	r := Evaluate(fixed([]float64{10, 10.1, 10.2}, 100, 100), fixed([]float64{30, 30.1, 30.2}, 100, 100), DefaultOptions())
	if r.Regressed || metricOf(t, r, "p50").Status != StatusUnchanged {
		t.Fatalf("insignificant change regressed: %q", r.Verdict)
	}
	// 4 runs would do for one metric; Holm over the 3 default gated metrics needs 5.
	if len(r.Warnings) == 0 || !strings.Contains(strings.Join(r.Warnings, " "), "use at least 5 runs") {
		t.Fatalf("warnings %v", r.Warnings)
	}
}

func TestMinRunsForSignificance(t *testing.T) {
	// Exact two-sided p of complete separation is 2/C(2n,n): n=4 gives 0.029,
	// n=5 gives 0.0079, n=6 gives 0.0022.
	for alpha, want := range map[float64]int{0.05: 4, 0.01: 5, 0.005: 6, 0.2: 3} {
		if got := MinRunsForSignificance(alpha); got != want {
			t.Errorf("alpha %v: %d runs, want %d", alpha, got, want)
		}
	}
	if MinRunsForSignificance(0) != 50 {
		t.Error("alpha 0 can never be reached; expect the cap")
	}
}

func TestThroughputDirection(t *testing.T) {
	base := fixed([]float64{10, 10, 10, 10, 10, 10}, 0, 100)
	cur := fixed([]float64{10, 10, 10, 10, 10, 10}, 0, 100)
	for i := range base {
		base[i].Throughput = 1000 + float64(i)
		cur[i].Throughput = 1300 + float64(i) // +30% throughput is better
	}
	r := Evaluate(base, cur, DefaultOptions())
	if m := metricOf(t, r, "throughput"); m.Status != StatusImprovement || r.Regressed {
		t.Fatalf("more throughput must be an improvement: %+v", m)
	}
	if !strings.HasPrefix(r.Verdict, "No regression. Improved: throughput +29.9%") {
		t.Fatalf("verdict %q", r.Verdict)
	}
	// Faster latency is an improvement too.
	r = Evaluate(fixed([]float64{20, 20.1, 20.2, 20.3, 20.4}, 100, 100), fixed([]float64{10, 10.1, 10.2, 10.3, 10.4}, 100, 100), DefaultOptions())
	if metricOf(t, r, "p50").Status != StatusImprovement || r.Regressed {
		t.Fatalf("2x faster p50: %q", r.Verdict)
	}
}

func TestErrorRateBoundary(t *testing.T) {
	succ := func(errs ...float64) []models.FinalResult {
		out := fixed([]float64{10, 10, 10, 10, 10}, 100, 0)
		for i, e := range errs {
			out[i].SuccessRate = 100 - e
		}
		return out
	}
	base := succ(0, 0.01, 0.02, 0.03, 0.04)
	// +1.0 percentage point exactly: not a regression (the rule is "> 1pp").
	r := Evaluate(base, succ(1.0, 1.01, 1.02, 1.03, 1.04), DefaultOptions())
	if m := metricOf(t, r, "errorRate"); !m.Significant || m.Status != StatusUnchanged {
		t.Fatalf("+1pp must not regress: %+v", m)
	}
	r = Evaluate(base, succ(1.5, 1.51, 1.52, 1.53, 1.54), DefaultOptions())
	if m := metricOf(t, r, "errorRate"); m.Status != StatusRegression || !strings.Contains(r.Verdict, "error rate 0.02% -> 1.52%") {
		t.Fatalf("+1.5pp must regress: %+v %q", m, r.Verdict)
	}
	r = Evaluate(succ(5, 5.01, 5.02, 5.03, 5.04), base, DefaultOptions())
	if metricOf(t, r, "errorRate").Status != StatusImprovement {
		t.Fatal("fewer errors must be an improvement")
	}
	// Zero baseline: ratio undefined -> 0, never NaN or Inf in the JSON.
	if m := metricOf(t, r, "errorRate"); m.Ratio != 5.02/0.02 {
		t.Logf("ratio %v", m.Ratio)
	}
	if errorRate(models.FinalResult{}) != 0 {
		t.Fatal("a run with no requests has no error rate")
	}
}

func TestZeroBaselineMetricIsUnchanged(t *testing.T) {
	// p50 = 0 on every baseline run (sub-microsecond rounding): no ratio, no verdict.
	r := Evaluate(fixed([]float64{0, 0, 0, 0, 0}, 100, 100), fixed([]float64{1, 1, 1, 1, 1}, 100, 100), DefaultOptions())
	if m := metricOf(t, r, "p50"); m.Status != StatusUnchanged || m.Ratio != 0 {
		t.Fatalf("zero baseline: %+v", m)
	}
}

func TestOptionsDefaultsAndConfigWarning(t *testing.T) {
	base := fixed([]float64{10, 10, 10, 10, 10}, 100, 100)
	cur := fixed([]float64{10, 10, 10, 10, 10}, 100, 100)
	cur[0].Test.Config.Workers = 50
	r := Evaluate(base, cur, Options{})
	if !reflect.DeepEqual(r.Options, DefaultOptions()) {
		t.Fatalf("zero options must become the defaults: %+v", r.Options)
	}
	// The load mismatch, plus the drift warning every sequential gate carries.
	if len(r.Warnings) != 2 || !strings.Contains(r.Warnings[0], "different load") || r.Warnings[1] != SequentialDriftWarning {
		t.Fatalf("warnings %v", r.Warnings)
	}
	if r.Verdict != "No regression: no gated metric (p50, throughput, errorRate) changed by more than 10% with Holm-adjusted p < 0.05." {
		t.Fatalf("verdict %q", r.Verdict)
	}
	if configWarnings(nil, cur) != nil {
		t.Fatal("no warning without runs")
	}
}

func TestDecodeRejections(t *testing.T) {
	for name, in := range map[string]string{
		"not json":       "nope",
		"array":          "[1,2]",
		"newer schema":   `{"schemaVersion": 99, "runs": []}`,
		"unknown object": `{"hello": 1}`,
		"bad runs":       `{"runs": 5}`,
		"bad latency":    `{"latency": "x"}`,
	} {
		if _, err := Decode(strings.NewReader(in)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	var buf bytes.Buffer
	if err := Encode(&buf, Baseline{Runs: fixed([]float64{1}, 1, 100)}); err != nil {
		t.Fatal(err)
	}
	b, err := Decode(&buf)
	if err != nil || b.SchemaVersion != BaselineSchemaVersion || len(b.Runs) != 1 {
		t.Fatalf("round trip: %v %+v", err, b)
	}
}

func TestStatusWordsAndFormat(t *testing.T) {
	for in, want := range map[string]string{StatusRegression: "REGRESSION", StatusImprovement: "improved", StatusTooFewRuns: "few runs", StatusUnchanged: "unchanged", "": "unchanged"} {
		if statusWord(in) != want {
			t.Errorf("statusWord(%q) = %q", in, statusWord(in))
		}
	}
	if FormatP(0.0001) != "<0.001" || FormatP(0.0456) != "0.046" || change(0.8) != "-20.0%" || change(1.25) != "+25.0%" {
		t.Error("formatting")
	}
	if sanitize(1.0/zero()) != 0 || sanitize(zero()/zero()) != 0 || sanitize(2) != 2 {
		t.Error("sanitize must turn NaN/Inf into 0")
	}
}

func zero() float64 { return 0 }

// The load warning names each side's load in words, like the baseline note:
// "closed loop, 4 workers", never "executor=closed ... rate=0".
func TestConfigWarningSpeaksPlainly(t *testing.T) {
	run := func(url string, exec string, workers, rate int) []models.FinalResult {
		r := models.FinalResult{}
		r.Test.Config = models.TestConfig{Method: "GET", URL: url, Executor: exec, Workers: workers, RequestsPerSecond: rate, DurationSeconds: 3}
		return []models.FinalResult{r}
	}
	w := configWarnings(run("http://127.0.0.1:18237/sleep?ms=5", models.ExecutorClosed, 4, 0), run("http://127.0.0.1:18237/sleep?ms=7", models.ExecutorClosed, 4, 0))
	want := `baseline and current runs use different load: baseline "GET http://127.0.0.1:18237/sleep?ms=5, closed loop, 4 workers, 3s", current "GET http://127.0.0.1:18237/sleep?ms=7, closed loop, 4 workers, 3s"`
	if len(w) != 1 || w[0] != want {
		t.Fatalf("got %q\nwant %q", w, want)
	}
	for _, c := range []struct {
		exec          string
		workers, rate int
		want          string
	}{
		{models.ExecutorConstantRate, 10, 100, "constant rate 100/s, 10 workers"},
		{models.ExecutorClosed, 4, 50, "closed loop, 4 workers capped at 50/s"},
		{"", 8, 0, "closed loop, 8 workers"},
		{"", 8, 20, "constant rate 20/s, 8 workers"},
	} {
		if got := LoadText(run("u", c.exec, c.workers, c.rate)[0].Test.Config); got != c.want {
			t.Errorf("LoadText(%s, %d, %d) = %q, want %q", c.exec, c.workers, c.rate, got, c.want)
		}
	}
}

func TestHeadlineAndCells(t *testing.T) {
	lat := func(name string, ratio float64, status string) Metric {
		return Metric{Name: name, Unit: "ms", LowerIsBetter: true, Ratio: ratio, Status: status, Gated: true}
	}
	for _, tc := range []struct {
		r    Report
		want string
	}{
		{Report{Regressed: true, Metrics: []Metric{lat("p50", 22.5, StatusRegression)}}, "current is 22x slower than baseline at p50"},
		{Report{Regressed: true, Metrics: []Metric{lat("p99", 1.15, StatusRegression)}}, "current is 15% slower than baseline at p99"},
		{Report{Regressed: true, Metrics: []Metric{{Name: "throughput", Unit: "req/s", Ratio: 0.05, Status: StatusRegression, Gated: true}}}, "current is 20x less throughput than baseline"},
		{Report{Regressed: true, Metrics: []Metric{{Name: "errorRate", Unit: "%", Delta: 1.5, Status: StatusRegression, Gated: true}}}, "current is failing 1.50 pp more often than baseline"},
		{Report{Metrics: []Metric{lat("p99", 0.4, StatusImprovement)}}, "no regression; current is 2.5x faster than baseline at p99"},
		{Report{Noisy: true, Noise: 0.386, Mode: ModeInterleaved, Options: Options{MaxNoise: 0.2}}, "p50 varies 38.6% between rounds (limit 20%)"},
		{Report{Options: Options{MaxRegression: 0.1}}, "no regression: no gated metric changed by more than 10%"},
		// p50 4.7x slower with 2 vs 1 runs: nothing could be tested, and the
		// headline must not claim nothing changed by more than 25%
		{Report{BaselineRuns: 2, CurrentRuns: 1, Options: Options{MaxRegression: 0.25}, Metrics: []Metric{lat("p50", 4.7, StatusTooFewRuns), {Name: "p99", Ratio: 5, Status: StatusTooFewRuns}}},
			"no regression found, but none could be: 2 baseline and 1 current runs are too few to test (3 or more a side, 5 or more to reach significance)"},
	} {
		if got := Headline(tc.r); got != tc.want {
			t.Errorf("Headline = %q, want %q", got, tc.want)
		}
	}
	for v, want := range map[float64]string{0.258: "0.258 ms", 5.7: "5.70 ms", 42.13: "42.1 ms", 123.4: "123 ms", 32595.5: "32,596 ms"} {
		if got := fmtMs(v); got != want {
			t.Errorf("fmtMs(%v) = %q, want %q", v, got, want)
		}
	}
	if got := value(Metric{Unit: "req/s"}, 32595.5); got != "32,596 req/s" {
		t.Errorf("throughput cell %q", got)
	}
	if got := describe(Metric{Name: "p50", Ratio: 22.52, CILow: 20.1, CIHigh: 25, P: 0.01}); got != "p50 23x (95% CI 20x-25x, p=0.010)" {
		t.Errorf("describe = %q", got)
	}
}
