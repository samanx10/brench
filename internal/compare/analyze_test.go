package compare

import (
	"math"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// sideFrom builds a side whose rounds have the given p99s (ms) and throughputs.
func sideFrom(label string, p99s, rps []float64, errPct float64) models.VsSide {
	s := models.VsSide{Label: label}
	for i, p := range p99s {
		s.Rounds = append(s.Rounds, models.RoundResult{
			Index:      i + 1,
			Throughput: rps[i],
			ErrorRate:  errPct,
			Latency:    models.LatencyStats{P50: p / 2, P95: p * 0.9, P99: p, P999: p * 1.2},
		})
	}
	s.Result.Latency = s.Rounds[0].Latency
	s.Result.Throughput = rps[0]
	s.Result.SuccessRate = 100 - errPct
	s.Result.Metrics.TotalRequests = 1000
	return s
}

func metric(t *testing.T, ms []models.VsMetric, name string) models.VsMetric {
	t.Helper()
	m, ok := metricByName(ms, name)
	if !ok {
		t.Fatalf("metric %s missing", name)
	}
	return m
}

func TestAnalyzeDetectsSlowerB(t *testing.T) {
	a := sideFrom("fast", []float64{1.0, 1.1, 0.9, 1.05, 0.95, 1.02}, []float64{1000, 990, 1010, 1005, 995, 1000}, 0)
	b := sideFrom("slow", []float64{3.0, 3.2, 2.9, 3.1, 2.95, 3.05}, []float64{400, 410, 390, 405, 395, 400}, 0)
	ms := Analyze(a, b, 0.05, 0.05)
	p99 := metric(t, ms, "p99")
	if !p99.Significant || p99.Better != "a" || p99.Ratio < 2.8 || p99.Ratio > 3.2 {
		t.Fatalf("p99 = %+v", p99)
	}
	if p99.CILow > p99.Ratio || p99.CIHigh < p99.Ratio {
		t.Fatalf("CI does not contain the ratio: %+v", p99)
	}
	if p99.P > 0.01 {
		t.Fatalf("p = %v, want exact 0.0022", p99.P)
	}
	thr := metric(t, ms, "throughput")
	if thr.LowerIsBetter || !thr.Significant || thr.Better != "a" || thr.Ratio > 0.5 {
		t.Fatalf("throughput = %+v (higher is better, A should win)", thr)
	}
	er := metric(t, ms, "errorRate")
	if er.Significant || er.Ratio != 1 {
		t.Fatalf("errorRate with no errors = %+v", er)
	}
	w, v := Verdict(a, b, ms, 0.05)
	if w != "a" || !strings.HasPrefix(v, "fast is 3.0x faster than slow at p99 (95% CI ") || !strings.Contains(v, "p = 0.002") {
		t.Fatalf("winner %q verdict %q", w, v)
	}
}

func TestAnalyzeBFasterInvertsFactor(t *testing.T) {
	a := sideFrom("node", []float64{4, 4.1, 3.9, 4.05, 3.95, 4}, []float64{100, 100, 100, 100, 100, 100}, 0)
	b := sideFrom("rust", []float64{1, 1.02, 0.98, 1.01, 0.99, 1}, []float64{100, 100, 100, 100, 100, 100}, 0)
	ms := Analyze(a, b, 0.05, 0.05)
	w, v := Verdict(a, b, ms, 0.05)
	if w != "b" || !strings.HasPrefix(v, "rust is 4.0x faster than node at p99") {
		t.Fatalf("winner %q verdict %q", w, v)
	}
	// Equal constant-rate throughput must not count as a difference.
	if m := metric(t, ms, "throughput"); m.Significant {
		t.Fatalf("throughput = %+v", m)
	}
}

func TestAnalyzeNoiseIsNoDifference(t *testing.T) {
	a := sideFrom("A", []float64{1.0, 1.3, 0.8, 1.1, 0.9, 1.2}, []float64{1000, 1000, 1000, 1000, 1000, 1000}, 0)
	b := sideFrom("B", []float64{1.1, 0.85, 1.25, 0.95, 1.05, 1.15}, []float64{1000, 1000, 1000, 1000, 1000, 1000}, 0)
	ms := Analyze(a, b, 0.05, 0.05)
	w, v := Verdict(a, b, ms, 0.05)
	if w != "" || !strings.HasPrefix(v, "No significant difference between A and B at p99") {
		t.Fatalf("winner %q verdict %q", w, v)
	}
}

func TestVerdictTooFewRounds(t *testing.T) {
	a := sideFrom("A", []float64{1, 1}, []float64{1, 1}, 0)
	b := sideFrom("B", []float64{3, 3}, []float64{1, 1}, 0)
	if w, v := Verdict(a, b, Analyze(a, b, 0.05, 0.05), 0.05); w != "" || !strings.Contains(v, "Not enough rounds") {
		t.Fatalf("winner %q verdict %q", w, v)
	}
	// Three rounds: even a 3x difference cannot reach p < 0.05, and the verdict says why.
	a = sideFrom("A", []float64{1, 1.1, 0.9}, []float64{1, 1, 1}, 0)
	b = sideFrom("B", []float64{3, 3.1, 2.9}, []float64{1, 1, 1}, 0)
	if w, v := Verdict(a, b, Analyze(a, b, 0.05, 0.05), 0.05); w != "" || !strings.Contains(v, "use more rounds") {
		t.Fatalf("winner %q verdict %q", w, v)
	}
}

func TestVerdictMixed(t *testing.T) {
	// A has the better tail, B the better throughput.
	a := sideFrom("A", []float64{1, 1.02, 0.98, 1.01, 0.99, 1}, []float64{100, 101, 99, 100, 100, 100}, 0)
	b := sideFrom("B", []float64{2, 2.02, 1.98, 2.01, 1.99, 2}, []float64{300, 301, 299, 300, 300, 300}, 0)
	w, v := Verdict(a, b, Analyze(a, b, 0.05, 0.05), 0.05)
	if w != "" || !strings.HasPrefix(v, "Mixed result: A is 2.0x faster than B at p99") || !strings.Contains(v, "B handles 3.0x the throughput of A") {
		t.Fatalf("winner %q verdict %q", w, v)
	}
}

func TestErrorRateNote(t *testing.T) {
	a := sideFrom("A", []float64{1, 1.02, 0.98, 1.01, 0.99, 1}, []float64{100, 100, 100, 100, 100, 100}, 0)
	b := sideFrom("B", []float64{1, 1.02, 0.98, 1.01, 0.99, 1}, []float64{100, 100, 100, 100, 100, 100}, 0)
	for i := range b.Rounds {
		b.Rounds[i].ErrorRate = 5 + float64(i)
	}
	b.Result.SuccessRate = 92
	ms := Analyze(a, b, 0.05, 0.05)
	er := metric(t, ms, "errorRate")
	if !er.Significant || er.Better != "a" || er.Ratio != 0 {
		t.Fatalf("errorRate = %+v", er)
	}
	if w, v := Verdict(a, b, ms, 0.05); w != "" || v != "No winner: B failed 8% of requests (A 0%); latency of failed requests is not comparable." {
		t.Fatalf("winner %q verdict %q", w, v)
	}
}

func TestNoWinnerWhenOneSideFailsEverything(t *testing.T) {
	// slow refuses every connection, so its "latency" is tiny: it must not win.
	fast := sideFrom("fast", []float64{10, 10.2, 9.8, 10.1, 9.9, 10}, []float64{100, 100, 100, 100, 100, 100}, 0)
	slow := sideFrom("slow", []float64{0.1, 0.12, 0.09, 0.11, 0.1, 0.1}, []float64{900, 900, 900, 900, 900, 900}, 100)
	w, v := Verdict(fast, slow, Analyze(fast, slow, 0.05, 0.05), 0.05)
	if w != "" || v != "No winner: slow failed 100% of requests (fast 0%); latency of failed requests is not comparable." {
		t.Fatalf("winner %q verdict %q", w, v)
	}
	// Both sides failing heavily, even equally, is no comparison either.
	a := sideFrom("A", []float64{1, 1, 1, 1, 1, 1}, []float64{100, 100, 100, 100, 100, 100}, 50)
	b := sideFrom("B", []float64{3, 3, 3, 3, 3, 3}, []float64{100, 100, 100, 100, 100, 100}, 50)
	if w, v := Verdict(a, b, Analyze(a, b, 0.05, 0.05), 0.05); w != "" || !strings.HasPrefix(v, "No winner: ") {
		t.Fatalf("winner %q verdict %q", w, v)
	}
}

func TestSmallEqualErrorRateKeepsWinner(t *testing.T) {
	a := sideFrom("A", []float64{1, 1.02, 0.98, 1.01, 0.99, 1}, []float64{100, 100, 100, 100, 100, 100}, 1)
	b := sideFrom("B", []float64{3, 3.1, 2.9, 3.05, 2.95, 3}, []float64{100, 100, 100, 100, 100, 100}, 1)
	if w, v := Verdict(a, b, Analyze(a, b, 0.05, 0.05), 0.05); w != "a" || strings.Contains(v, "No winner") {
		t.Fatalf("winner %q verdict %q", w, v)
	}
}

func TestMinP(t *testing.T) {
	for n, want := range map[int]float64{3: 0.1, 4: 2.0 / 70, 6: 2.0 / 924} {
		if got := MinP(n); math.Abs(got-want) > 1e-12 {
			t.Fatalf("MinP(%d) = %v, want %v", n, got, want)
		}
	}
}

func sideBySide(a, b models.VsSide) models.Comparison {
	c := models.Comparison{Status: models.StatusCompleted, A: a, B: b}
	c.Config.Rounds, c.Config.RoundSeconds, c.Config.Alpha, c.Config.MinChange = len(a.Rounds), 10, 0.05, 0.05
	c.Config.LabelA, c.Config.LabelB = a.Label, b.Label
	c.Metrics = Analyze(a, b, 0.05, 0.05)
	c.Winner, c.Verdict = Verdict(a, b, c.Metrics, 0.05)
	return c
}
