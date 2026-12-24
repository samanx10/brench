package gate

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// runs builds n synthetic results around p50 ms with relative jitter.
func runs(n int, p50, rps, errPct, jitter float64, seed uint64) []models.FinalResult {
	rng := rand.New(rand.NewPCG(seed, seed*7+1))
	out := make([]models.FinalResult, n)
	for i := range out {
		j := func() float64 { return 1 + jitter*(2*rng.Float64()-1) }
		lat := p50 * j()
		out[i] = models.FinalResult{
			SchemaVersion: 2,
			Test:          models.Test{Config: models.TestConfig{URL: "http://127.0.0.1:1/x", Method: "GET", Workers: 10, DurationSeconds: 5}},
			Metrics:       models.MetricsSnapshot{TotalRequests: 1000},
			Latency:       models.LatencyStats{P50: lat, P95: lat * 1.5, P99: lat * 2},
			Throughput:    rps * j(),
			SuccessRate:   100 - errPct,
		}
	}
	return out
}

func status(r Report, name string) string {
	for _, m := range r.Metrics {
		if m.Name == name {
			return m.Status
		}
	}
	return "missing"
}

func TestSameRunsPass(t *testing.T) {
	base := runs(7, 10, 1000, 0, 0.02, 1)
	cur := runs(7, 10, 1000, 0, 0.02, 2)
	r := Evaluate(base, cur, DefaultOptions())
	if r.Regressed {
		t.Fatalf("same distribution regressed: %s", r.Verdict)
	}
}

func TestTwentyPercentSlowerFails(t *testing.T) {
	base := runs(7, 10, 1000, 0, 0.02, 1)
	cur := runs(7, 12, 1000, 0, 0.02, 2)
	r := Evaluate(base, cur, DefaultOptions())
	if !r.Regressed {
		t.Fatalf("20%% slower passed: %s", r.Verdict)
	}
	if s := status(r, "p50"); s != StatusRegression {
		t.Errorf("p50 = %s, want regression", s)
	}
	// Tail percentiles are reported but not gated by default; the report
	// says they would have failed and how to gate on them.
	for _, n := range []string{"p95", "p99"} {
		if s := status(r, n); s != StatusNotGated {
			t.Errorf("%s = %s, want not-gated", n, s)
		}
	}
	if w := strings.Join(r.Warnings, " "); !strings.Contains(w, "p99 would fail on its own") || !strings.Contains(w, "--metrics p50,throughput,errorRate,p99") {
		t.Errorf("warnings: %s", w)
	}
	all := DefaultOptions()
	all.GatedMetrics = MetricNames
	ra := Evaluate(base, cur, all)
	for _, n := range []string{"p50", "p95", "p99"} {
		if s := status(ra, n); s != StatusRegression {
			t.Errorf("all gated: %s = %s, want regression", n, s)
		}
	}
	if s := status(r, "throughput"); s != StatusUnchanged {
		t.Errorf("throughput = %s", s)
	}
	if !strings.Contains(r.Verdict, "p50 +") {
		t.Errorf("verdict: %s", r.Verdict)
	}
}

func TestNoisyButSamePasses(t *testing.T) {
	// 25% jitter per run, same centre: individual runs differ by more than
	// the 10% threshold, but the distributions are the same.
	for seed := uint64(1); seed <= 20; seed++ {
		base := runs(7, 10, 1000, 0, 0.25, seed)
		cur := runs(7, 10, 1000, 0, 0.25, seed+100)
		r := Evaluate(base, cur, DefaultOptions())
		if r.Regressed {
			t.Fatalf("seed %d: noisy same regressed: %s", seed, r.Verdict)
		}
	}
}

func TestSmallSignificantChangeBelowThresholdPasses(t *testing.T) {
	base := runs(7, 10, 1000, 0, 0.005, 1)
	cur := runs(7, 10.5, 1000, 0, 0.005, 2) // +5%: significant, under 10%
	r := Evaluate(base, cur, DefaultOptions())
	if r.Regressed {
		t.Fatalf("5%% change failed the gate: %s", r.Verdict)
	}
}

func TestThroughputDropFails(t *testing.T) {
	r := Evaluate(runs(7, 10, 1000, 0, 0.02, 1), runs(7, 10, 700, 0, 0.02, 2), DefaultOptions())
	if s := status(r, "throughput"); s != StatusRegression {
		t.Fatalf("throughput drop = %s", s)
	}
	r = Evaluate(runs(7, 10, 1000, 0, 0.02, 1), runs(7, 10, 1400, 0, 0.02, 2), DefaultOptions())
	if s := status(r, "throughput"); s != StatusImprovement || r.Regressed {
		t.Fatalf("throughput gain = %s regressed=%v", s, r.Regressed)
	}
}

func TestErrorRate(t *testing.T) {
	r := Evaluate(runs(7, 10, 1000, 0, 0.02, 1), runs(7, 10, 1000, 0, 0.02, 2), DefaultOptions())
	if m := r.Metrics[4]; m.Status != StatusUnchanged || m.Ratio != 0 {
		t.Fatalf("zero errors: %+v", m)
	}
	cur := runs(7, 10, 1000, 0, 0.02, 2)
	for i := range cur {
		cur[i].SuccessRate = 95 - float64(i)*0.1
	}
	r = Evaluate(runs(7, 10, 1000, 0, 0.02, 1), cur, DefaultOptions())
	if s := status(r, "errorRate"); s != StatusRegression {
		t.Fatalf("5%% errors = %s", s)
	}
}

func TestTooFewRuns(t *testing.T) {
	r := Evaluate(runs(2, 10, 1000, 0, 0.02, 1), runs(2, 20, 1000, 0, 0.02, 2), DefaultOptions())
	if r.Regressed || status(r, "p50") != StatusTooFewRuns || len(r.Warnings) == 0 {
		t.Fatalf("too few runs: %+v", r)
	}
	if MinRunsForSignificance(0.05) != 4 {
		t.Fatalf("min runs = %d", MinRunsForSignificance(0.05))
	}
}

func TestDecodeBaselineAndSingleRun(t *testing.T) {
	var buf bytes.Buffer
	if err := Encode(&buf, Baseline{Runs: runs(3, 10, 1000, 0, 0, 1)}); err != nil {
		t.Fatal(err)
	}
	b, err := Decode(&buf)
	if err != nil || len(b.Runs) != 3 || b.SchemaVersion != 1 {
		t.Fatalf("baseline: %v %+v", err, b)
	}
	b, err = Decode(strings.NewReader(`{"schemaVersion":2,"latency":{"p50":3}}`))
	if err != nil || len(b.Runs) != 1 || b.Runs[0].Latency.P50 != 3 {
		t.Fatalf("single run: %v %+v", err, b)
	}
	if _, err := Decode(strings.NewReader(`{"x":1}`)); err == nil {
		t.Fatal("want error")
	}
	if _, err := Decode(strings.NewReader(`{"schemaVersion":99,"runs":[]}`)); err == nil {
		t.Fatal("want error for future schema")
	}
}

func TestRenderers(t *testing.T) {
	r := Evaluate(runs(5, 10, 1000, 0, 0.02, 1), runs(5, 12, 1000, 0, 0.02, 2), DefaultOptions())
	var md, txt, js bytes.Buffer
	if err := WriteMarkdown(&md, r); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(md.String(), CommentMarker+"\n") || !strings.Contains(md.String(), "FAIL") || !strings.Contains(md.String(), "**REGRESSION**") {
		t.Fatalf("markdown:\n%s", md.String())
	}
	if err := WriteText(&txt, r); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(txt.String(), "\n") {
		if len([]rune(line)) > 80 && !strings.Contains(line, "Regression:") && !strings.Contains(line, "warning:") {
			t.Errorf("line over 80 columns: %q", line)
		}
	}
	if !strings.Contains(md.String(), "| Adjusted p |") || !strings.Contains(txt.String(), "Holm-adjusted") || !strings.Contains(txt.String(), "not gated") {
		t.Fatalf("adjusted p missing:\n%s\n%s", md.String(), txt.String())
	}
	if err := WriteJSON(&js, r); err != nil || !strings.Contains(js.String(), `"regressed": true`) || !strings.Contains(js.String(), `"adjustedP"`) || !strings.Contains(js.String(), `"gatedMetrics"`) {
		t.Fatalf("json: %v %s", err, js.String())
	}
}
