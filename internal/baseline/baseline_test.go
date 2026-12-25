package baseline

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// synth is a run whose whole-run p50/p95/p99 are p, 1.5p, 2p, with n
// per-second windows that scatter slightly around the same values.
func synth(p, rps float64, n int, failedPct float64) models.FinalResult {
	r := models.FinalResult{
		Latency:    models.LatencyStats{P50: p, P95: 1.5 * p, P99: 2 * p},
		Throughput: rps,
		Metrics:    models.MetricsSnapshot{TotalRequests: 10000, FailedRequests: int64(failedPct * 100)},
	}
	r.Test.Config = models.TestConfig{Method: "GET", URL: "http://127.0.0.1:1/", Workers: 10, DurationSeconds: n}
	for i := 0; i < n; i++ {
		j := 1 + float64(i%5-2)*0.01 // +-2% scatter
		r.Intervals = append(r.Intervals, models.IntervalStat{
			T: float64(i + 1), Requests: 1000, Failed: int64(failedPct * 10), RPS: rps * j,
			P50Ms: p * j, P95Ms: 1.5 * p * j, P99Ms: 2 * p * j,
		})
	}
	return r
}

func metric(t *testing.T, b models.BaselineComparison, name string) models.BaselineMetric {
	t.Helper()
	for _, m := range b.Metrics {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("no metric %s", name)
	return models.BaselineMetric{}
}

func TestParseFailOn(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"10%", "p50:10%,p95:10%,p99:10%,rps:-10%"},
		{"0.1", "p50:10%,p95:10%,p99:10%,rps:-10%"},
		{"p99:10%,rps:-5%", "p99:10%,rps:-5%"},
		{"P99:12%, throughput:5%, error-rate:1", "p99:12%,rps:-5%,errorRate:1pp"},
		{"errors:0.5pp", "errorRate:0.5pp"},
	} {
		_, got, err := ParseFailOn(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseFailOn(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "p42:10%", "p99", "p99:abc", "0", "p99:0%", "error-rate:x"} {
		if _, _, err := ParseFailOn(bad); err == nil {
			t.Errorf("ParseFailOn(%q): want an error", bad)
		}
	}
}

func TestCompareRegressionSignificant(t *testing.T) {
	fo, _, _ := ParseFailOn("p99:10%")
	b := Compare([]models.FinalResult{synth(10, 1000, 20, 0)}, synth(11.2, 1000, 20, 0), Options{Source: "prev.json", FailOn: fo})
	if b.Method != MethodWindows || b.Confidence != ConfidenceMedium {
		t.Fatalf("method %s confidence %s", b.Method, b.Confidence)
	}
	p99 := metric(t, b, P99)
	if p99.Change < 0.119 || p99.Change > 0.121 {
		t.Fatalf("p99 change %v, want 0.12", p99.Change)
	}
	if !p99.Significant || p99.Status != StatusRegression || !b.Regressed {
		t.Fatalf("p99 %+v regressed %v", p99, b.Regressed)
	}
	if p50 := metric(t, b, P50); p50.Status != StatusWorse || p50.Threshold != nil {
		t.Fatalf("p50 not gated: %+v", p50)
	}
	if rps := metric(t, b, RPS); rps.Status != StatusUnchanged || rps.Significant {
		t.Fatalf("rps %+v", rps)
	}
	line := Line(p99)
	if !strings.HasPrefix(line, "p99 +12% vs baseline (significant)") || !strings.Contains(line, "REGRESSION (limit +10%)") {
		t.Fatalf("line %q", line)
	}
	if h := Headline(b); h != line {
		t.Fatalf("headline %q", h)
	}
	if _, err := json.Marshal(b); err != nil {
		t.Fatal(err)
	}
}

func TestCompareWithinLimitPasses(t *testing.T) {
	fo, _, _ := ParseFailOn("p99:20%,rps:5%")
	b := Compare([]models.FinalResult{synth(10, 1000, 20, 0)}, synth(11.2, 1000, 20, 0), Options{FailOn: fo})
	if b.Regressed {
		t.Fatalf("+12%% is within a 20%% limit: %+v", metric(t, b, P99))
	}
	if metric(t, b, P99).Status != StatusWorse {
		t.Fatal("p99 should still read as worse")
	}
}

func TestCompareThroughputDrop(t *testing.T) {
	fo, _, _ := ParseFailOn("rps:-5%")
	b := Compare([]models.FinalResult{synth(10, 1000, 20, 0)}, synth(10, 900, 20, 0), Options{FailOn: fo})
	rps := metric(t, b, RPS)
	if rps.Status != StatusRegression || !strings.Contains(Line(rps), "rps -10%") || !strings.Contains(Line(rps), "limit -5%") {
		t.Fatalf("rps %+v: %s", rps, Line(rps))
	}
	// Faster is never a regression, whatever the limit.
	b = Compare([]models.FinalResult{synth(10, 900, 20, 0)}, synth(10, 1000, 20, 0), Options{FailOn: fo})
	if b.Regressed || metric(t, b, RPS).Status != StatusBetter {
		t.Fatalf("rps up: %+v", metric(t, b, RPS))
	}
}

func TestCompareNoiseIsNotSignificant(t *testing.T) {
	// Same distribution, windows shifted by one: not significant.
	base := synth(10, 1000, 20, 0)
	cur := synth(10, 1000, 20, 0)
	cur.Intervals = append(cur.Intervals[1:], cur.Intervals[0])
	cur.Latency.P99 = 20.6 // +3% whole-run p99, inside the window scatter
	fo, _, _ := ParseFailOn("p99:1%")
	b := Compare([]models.FinalResult{base}, cur, Options{FailOn: fo})
	p99 := metric(t, b, P99)
	if p99.Significant || p99.Status != StatusUnchanged || b.Regressed {
		t.Fatalf("p99 %+v", p99)
	}
	if !strings.Contains(Line(p99), "not significant, p = ") {
		t.Fatalf("line %q", Line(p99))
	}
}

func TestComparePercentilesOnlyLowConfidence(t *testing.T) {
	base, cur := synth(10, 1000, 2, 0), synth(13, 1000, 2, 0)
	fo, _, _ := ParseFailOn("p99:10%")
	b := Compare([]models.FinalResult{base}, cur, Options{FailOn: fo})
	if b.Method != MethodPercentiles || b.Confidence != ConfidenceLow {
		t.Fatalf("method %s confidence %s", b.Method, b.Confidence)
	}
	p99 := metric(t, b, P99)
	if p99.P != nil || p99.Status != StatusRegression || !b.Regressed {
		t.Fatalf("untested over the limit fails on the change alone: %+v", p99)
	}
	if p50 := metric(t, b, P50); p50.Status != StatusUntested {
		t.Fatalf("p50 %+v", p50)
	}
	if !strings.Contains(Line(p99), "not tested, low confidence") || !strings.Contains(strings.Join(b.Notes, " "), "Low confidence") {
		t.Fatalf("line %q notes %v", Line(p99), b.Notes)
	}
}

func TestCompareErrorRatePoints(t *testing.T) {
	fo, _, _ := ParseFailOn("error-rate:1")
	b := Compare([]models.FinalResult{synth(10, 1000, 20, 0)}, synth(10, 1000, 20, 3), Options{FailOn: fo})
	er := metric(t, b, ErrorRate)
	if er.Change != 3 || er.Status != StatusRegression || !strings.Contains(Line(er), "error rate +3.00 pp") {
		t.Fatalf("error rate %+v: %s", er, Line(er))
	}
}

func TestCompareMultipleRunsAndConfigDiff(t *testing.T) {
	a, b2, c := synth(10, 1000, 10, 0), synth(12, 1000, 10, 0), synth(11, 1000, 10, 0)
	cur := synth(11, 1000, 10, 0)
	cur.Test.Config.Workers = 50
	b := Compare([]models.FinalResult{a, b2, c}, cur, Options{})
	if b.Runs != 3 || metric(t, b, P50).Baseline != 11 {
		t.Fatalf("runs %d baseline p50 %v", b.Runs, metric(t, b, P50).Baseline)
	}
	notes := strings.Join(b.Notes, " ")
	if !strings.Contains(notes, "different load") || !strings.Contains(notes, "3 runs") {
		t.Fatalf("notes %v", b.Notes)
	}
	if b.Regressed || b.FailOn != "" {
		t.Fatal("no limits: never regressed")
	}
}

func TestCompareZeroBaselineIsFinite(t *testing.T) {
	base := synth(0, 0, 0, 0)
	b := Compare([]models.FinalResult{base}, synth(10, 1000, 6, 0), Options{})
	if _, err := json.Marshal(b); err != nil {
		t.Fatal(err)
	}
	if metric(t, b, P99).Change != 0 {
		t.Fatal("change from 0 must be 0, not Inf")
	}
}

// The load-difference note names the load model in words: a closed loop is
// "closed loop, N workers", never "rate=0".
func TestConfigDiffNamesTheLoadModel(t *testing.T) {
	closed := func(workers, cap int) models.FinalResult {
		r := synth(10, 1000, 10, 0)
		r.Test.Config = models.TestConfig{Method: "GET", URL: "https://api.example.com/", Executor: models.ExecutorClosed, Workers: workers, RequestsPerSecond: cap, DurationSeconds: 10}
		return r
	}
	fixed := closed(10, 200)
	fixed.Test.Config.Executor = models.ExecutorConstantRate
	for _, tc := range []struct {
		base, cur models.FinalResult
		want      []string
	}{
		{closed(4, 0), closed(8, 0), []string{"(GET https://api.example.com/, closed loop, 4 workers, 10s)", "(GET https://api.example.com/, closed loop, 8 workers, 10s)"}},
		{closed(4, 50), closed(4, 0), []string{"closed loop, 4 workers capped at 50/s", "closed loop, 4 workers, 10s"}},
		{fixed, closed(10, 0), []string{"constant rate 200/s, 10 workers", "closed loop, 10 workers"}},
	} {
		note := configDiff(tc.base, tc.cur)
		if strings.Contains(note, "rate=") {
			t.Errorf("note says rate=: %s", note)
		}
		for _, w := range tc.want {
			if !strings.Contains(note, w) {
				t.Errorf("note %q lacks %q", note, w)
			}
		}
	}
	if note := configDiff(closed(4, 0), closed(4, 0)); note != "" {
		t.Errorf("same load: %q", note)
	}
}
