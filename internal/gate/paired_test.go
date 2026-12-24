package gate

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// round builds one synthetic round result with the given p50 (ms).
func round(p50, rps float64) models.FinalResult {
	return models.FinalResult{
		SchemaVersion: 2,
		Test:          models.Test{Config: models.TestConfig{URL: "http://127.0.0.1:1/x", Method: "GET", Workers: 10, DurationSeconds: 5}},
		Metrics:       models.MetricsSnapshot{TotalRequests: 1000},
		Latency:       models.LatencyStats{P50: p50, P95: p50 * 1.5, P99: p50 * 2},
		Throughput:    rps,
		SuccessRate:   100,
	}
}

// pairs builds n paired rounds: the machine speed of round i is drift(i), the
// current build is factor times the baseline, and jitter(i, side) adds small
// per-run noise.
func pairs(n int, factor float64, drift func(i int) float64, jitter func(i, side int) float64) (base, cur []models.FinalResult) {
	for i := 0; i < n; i++ {
		d := drift(i)
		b := 10 * d * jitter(i, 0)
		c := 10 * d * factor * jitter(i, 1)
		base = append(base, round(b, 1000/d))
		cur = append(cur, round(c, 1000/(d*factor)))
	}
	return
}

func flat(int) float64 { return 1 }

// smallJitter is deterministic +-2% noise that differs per round and side.
func smallJitter(i, side int) float64 {
	return 1 + 0.02*float64((i*7+side*3)%5-2)/2
}

func TestPairedSamePasses(t *testing.T) {
	base, cur := pairs(6, 1, flat, smallJitter)
	r := EvaluatePaired(base, cur, DefaultOptions())
	if r.Regressed || r.Noisy || r.Status != GatePass || r.Mode != ModeInterleaved {
		t.Fatalf("same: status %s noise %.3f: %s", r.Status, r.Noise, r.Verdict)
	}
}

func TestPairedTwentyPercentSlowerFails(t *testing.T) {
	base, cur := pairs(DefaultRounds(DefaultOptions()), 1.2, flat, smallJitter)
	r := EvaluatePaired(base, cur, DefaultOptions())
	if !r.Regressed || r.Status != GateFail {
		t.Fatalf("20%% slower passed: %s", r.Verdict)
	}
	for _, n := range []string{"p50", "throughput"} {
		if s := status(r, n); s != StatusRegression {
			t.Errorf("%s = %s, want regression", n, s)
		}
	}
	for _, n := range []string{"p95", "p99"} {
		if s := status(r, n); s != StatusNotGated {
			t.Errorf("%s = %s, want not-gated", n, s)
		}
	}
	m := metricByName(r.Metrics, "p50")
	if m.Ratio < 1.15 || m.Ratio > 1.25 || m.AdjustedP > 0.05 || m.AdjustedP < m.P || m.CILow > m.Ratio || m.CIHigh < m.Ratio {
		t.Errorf("p50: %+v", m)
	}
}

// TestDriftSequentialFalseFailsInterleavedPasses is the case that motivates
// the interleaved gate: an unchanged build, but the runner gets 50% slower
// half way through. A sequential gate measures the baseline while the machine
// is quiet and the PR while it is loaded, and fails even with its larger 25%
// threshold. Interleaved rounds see the slowdown on both sides and pass.
func TestDriftSequentialFalseFailsInterleavedPasses(t *testing.T) {
	// Sequential: baseline earlier (quiet), current later (loaded).
	seqBase, _ := pairs(6, 1, flat, smallJitter)
	_, seqCur := pairs(6, 1, func(int) float64 { return 1.5 }, smallJitter)
	so := DefaultOptions()
	so.MaxRegression = DefaultSequentialMaxRegression
	sr := Evaluate(seqBase, seqCur, so)
	if !sr.Regressed {
		t.Fatalf("sequential under drift should (wrongly) fail: %s", sr.Verdict)
	}
	if !strings.Contains(strings.Join(sr.Warnings, " "), "different times") || sr.Mode != ModeSequential {
		t.Fatalf("sequential drift warning missing: %v", sr.Warnings)
	}

	// Interleaved: the first half of the rounds is 1.5x slower on both sides.
	drift := func(i int) float64 {
		if i < 3 {
			return 1.5
		}
		return 1
	}
	base, cur := pairs(6, 1, drift, smallJitter)
	r := EvaluatePaired(base, cur, DefaultOptions())
	if r.Regressed || r.Noisy || r.Status != GatePass {
		t.Fatalf("interleaved under drift: status %s noise %.3f: %s", r.Status, r.Noise, r.Verdict)
	}
	// The same rounds treated as unpaired samples are far noisier.
	if u := Evaluate(base, cur, DefaultOptions()); u.Noise < 0.15 {
		t.Fatalf("unpaired noise under drift = %.3f, expected large", u.Noise)
	}
}

func TestPairedNoiseIsTooNoisyToJudge(t *testing.T) {
	// Per-round ratios swing +-40% around 1: no consistent direction.
	swing := []float64{0.6, 1.4, 0.7, 1.35, 0.65, 1.3}
	var base, cur []models.FinalResult
	for _, s := range swing {
		base = append(base, round(10, 1000))
		cur = append(cur, round(10*s, 1000/s))
	}
	r := EvaluatePaired(base, cur, DefaultOptions())
	if r.Regressed || !r.Noisy || r.Status != GateNoisy {
		t.Fatalf("want noisy: status %s noise %.3f: %s", r.Status, r.Noise, r.Verdict)
	}
	if !strings.HasPrefix(r.Verdict, "Too noisy to judge") {
		t.Fatalf("verdict: %s", r.Verdict)
	}
	var txt, md bytes.Buffer
	_ = WriteText(&txt, r)
	_ = WriteMarkdown(&md, r)
	if !strings.Contains(txt.String(), "TOO NOISY TO JUDGE") || !strings.Contains(md.String(), "TOO NOISY TO JUDGE") {
		t.Fatalf("render:\n%s\n%s", txt.String(), md.String())
	}
	for _, line := range strings.Split(txt.String(), "\n") {
		if len([]rune(line)) > 80 && !strings.Contains(line, "Too noisy") && !strings.Contains(line, "warning:") {
			t.Errorf("line over 80 columns: %q", line)
		}
	}
}

func TestPairedFiveRoundsWarns(t *testing.T) {
	base, cur := pairs(5, 2, flat, smallJitter)
	r := EvaluatePaired(base, cur, DefaultOptions())
	if r.Regressed {
		t.Fatalf("5 pairs cannot be significant: %s", r.Verdict)
	}
	if !strings.Contains(strings.Join(r.Warnings, " "), "at least 7 rounds") {
		t.Fatalf("warnings: %v", r.Warnings)
	}
	if MinPairsForSignificance(0.05) != 6 {
		t.Fatalf("min pairs = %d", MinPairsForSignificance(0.05))
	}
	one := DefaultOptions()
	one.GatedMetrics = []string{"p50"}
	if d, d1 := DefaultRounds(DefaultOptions()), DefaultRounds(one); d != 8 || d1 != 7 {
		t.Fatalf("default rounds = %d (3 metrics), %d (p50 only)", d, d1)
	}
}

func TestPairedErrorRate(t *testing.T) {
	base, cur := pairs(8, 1, flat, smallJitter)
	for i := range cur {
		cur[i].SuccessRate = 95 - float64(i)*0.1
	}
	r := EvaluatePaired(base, cur, DefaultOptions())
	if s := status(r, "errorRate"); s != StatusRegression {
		t.Fatalf("errorRate = %s: %s", s, r.Verdict)
	}
}
