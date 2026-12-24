package gate

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// The simulations below check the property the gate promises: for an
// unchanged build, the chance that the gate fails is at most alpha, and a
// real 20% slowdown is still caught. They are deterministic (seeded).

// noise is the per-run relative scatter of each metric. Tail percentiles
// scatter much more than p50: they rest on the slowest 1-5% of requests.
type noise struct{ p50, p95, p99, rps, errMean float64 }

var realistic = noise{p50: 0.04, p95: 0.10, p99: 0.30, rps: 0.04, errMean: 0.2}

// simRun draws one run. speed is the machine (shared by both sides of an
// interleaved round), factor the build (1 = unchanged, 1.2 = 20% slower).
func simRun(rng *rand.Rand, speed, factor float64, nz noise) models.FinalResult {
	ln := func(s float64) float64 { return math.Exp(s * rng.NormFloat64()) }
	base := 10 * speed * factor
	errPct := 0.0
	if nz.errMean > 0 && rng.Float64() < 0.3 {
		errPct = rng.ExpFloat64() * nz.errMean
	}
	return models.FinalResult{
		SchemaVersion: 2,
		Test:          models.Test{Config: models.TestConfig{URL: "http://127.0.0.1:1/x", Method: "GET", Workers: 10, DurationSeconds: 5}},
		Metrics:       models.MetricsSnapshot{TotalRequests: 1000},
		// Independent noise per metric is the worst case for a family of
		// tests: correlated metrics would fail together, not separately.
		Latency:     models.LatencyStats{P50: base * ln(nz.p50), P95: 1.5 * base * ln(nz.p95), P99: 2 * base * ln(nz.p99)},
		Throughput:  1000 / (speed * factor) * ln(nz.rps),
		SuccessRate: 100 - errPct,
	}
}

func simPaired(rng *rand.Rand, n int, factor float64, nz noise) (base, cur []models.FinalResult) {
	for i := 0; i < n; i++ {
		speed := math.Exp(0.3 * rng.NormFloat64()) // drift between rounds, cancels in the pair
		base = append(base, simRun(rng, speed, 1, nz))
		cur = append(cur, simRun(rng, speed, factor, nz))
	}
	return
}

func simSequential(rng *rand.Rand, n int, factor float64, nz noise) (base, cur []models.FinalResult) {
	for i := 0; i < n; i++ {
		base = append(base, simRun(rng, 1, 1, nz))
		cur = append(cur, simRun(rng, 1, factor, nz))
	}
	return
}

// uncorrectedFail is what the gate did before the Holm correction: every
// metric tested at alpha on its own, any one can fail the build.
func uncorrectedFail(r Report, o Options) bool {
	for _, m := range r.Metrics {
		if m.Status == StatusTooFewRuns || m.P >= o.Alpha {
			continue
		}
		mm := m
		if classify(&mm, true, o) == StatusRegression {
			return true
		}
	}
	return false
}

// worstCase removes the size threshold, so every significant change in the
// wrong direction fails: the false-fail rate is then set by the tests alone.
func worstCase(gated []string) Options {
	o := DefaultOptions()
	o.MaxRegression = 1e-9
	o.MaxErrorIncrease = 1e-9
	o.GatedMetrics = gated
	return o
}

// tolerance is three binomial standard errors of a rate alpha over n trials.
func tolerance(alpha float64, n int) float64 { return 3 * math.Sqrt(alpha*(1-alpha)/float64(n)) }

func TestSimUnchangedFalseFailRateAtMostAlpha(t *testing.T) {
	trials := 1200
	if testing.Short() {
		trials = 300
	}
	cases := []struct {
		name  string
		mode  string
		gated []string
		opts  func([]string) Options
	}{
		{"interleaved default metrics, no threshold", ModeInterleaved, DefaultGatedMetrics, worstCase},
		{"interleaved all metrics, no threshold", ModeInterleaved, MetricNames, worstCase},
		{"interleaved all metrics, 10% threshold", ModeInterleaved, MetricNames, func(g []string) Options { o := DefaultOptions(); o.GatedMetrics = g; return o }},
		{"sequential default metrics, no threshold", ModeSequential, DefaultGatedMetrics, worstCase},
		{"sequential all metrics, no threshold", ModeSequential, MetricNames, worstCase},
	}
	for ci, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := c.opts(c.gated)
			rng := rand.New(rand.NewPCG(uint64(ci)+1, 42))
			n := trials
			if c.mode == ModeSequential {
				n = trials / 2 // the bootstrap per metric makes these slower
			}
			fails, oldFails := 0, 0
			for i := 0; i < n; i++ {
				var r Report
				if c.mode == ModeInterleaved {
					b, cur := simPaired(rng, DefaultRounds(o), 1, realistic)
					r = EvaluatePaired(b, cur, o)
				} else {
					b, cur := simSequential(rng, 5, 1, realistic)
					r = Evaluate(b, cur, o)
				}
				if r.Regressed {
					fails++
				}
				ungated := o
				ungated.GatedMetrics = MetricNames
				if uncorrectedFail(r, ungated) {
					oldFails++
				}
			}
			rate, old := float64(fails)/float64(n), float64(oldFails)/float64(n)
			t.Logf("%d unchanged comparisons: false-fail %.4f with Holm over %d metrics; %.4f uncorrected over all 5 (alpha %.2g)",
				n, rate, len(c.gated), old, o.Alpha)
			if limit := o.Alpha + tolerance(o.Alpha, n); rate > limit {
				t.Fatalf("false-fail rate %.4f > alpha %.2g + tolerance (%.4f)", rate, o.Alpha, limit)
			}
		})
	}
}

func TestSimUncorrectedGateFailsTooOften(t *testing.T) {
	// The motivation: testing five metrics at alpha 0.05 each fails an
	// unchanged build far more often than 5% when nothing else stops it.
	o := worstCase(MetricNames)
	rng := rand.New(rand.NewPCG(7, 7))
	const n = 1000
	old := 0
	for i := 0; i < n; i++ {
		b, cur := simPaired(rng, DefaultRounds(o), 1, realistic)
		if uncorrectedFail(EvaluatePaired(b, cur, o), o) {
			old++
		}
	}
	rate := float64(old) / n
	t.Logf("uncorrected false-fail rate over 5 metrics: %.4f", rate)
	if rate <= o.Alpha {
		t.Fatalf("expected the uncorrected rate to exceed alpha, got %.4f", rate)
	}
}

func TestSimTwentyPercentSlowerIsDetected(t *testing.T) {
	const trials = 500
	for _, mode := range []string{ModeInterleaved, ModeSequential} {
		t.Run(mode, func(t *testing.T) {
			o := DefaultOptions() // real thresholds: 10%
			rng := rand.New(rand.NewPCG(99, 1))
			hits := 0
			for i := 0; i < trials; i++ {
				var r Report
				if mode == ModeInterleaved {
					b, cur := simPaired(rng, DefaultRounds(o), 1.2, realistic)
					r = EvaluatePaired(b, cur, o)
				} else {
					b, cur := simSequential(rng, 5, 1.2, realistic)
					r = Evaluate(b, cur, o)
				}
				if r.Regressed {
					hits++
				}
			}
			power := float64(hits) / trials
			t.Logf("%s: 20%% slower detected in %.3f of %d comparisons", mode, power, trials)
			if power < 0.9 {
				t.Fatalf("power %.3f < 0.9", power)
			}
		})
	}
}

func TestHolm(t *testing.T) {
	got := holm([]float64{0.01, 0.04, 0.03, 0.5})
	want := []float64{0.04, 0.09, 0.09, 0.5}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-12 {
			t.Fatalf("holm = %v, want %v", got, want)
		}
	}
	if a := holm([]float64{0.6, 0.6}); a[0] != 1 || a[1] != 1 {
		t.Fatalf("capped at 1: %v", a)
	}
}

func TestParseMetrics(t *testing.T) {
	for in, want := range map[string]string{
		"p99,p50":            "p50,p99",
		"P50, Throughput":    "p50,throughput",
		"error-rate,p50,p50": "p50,errorRate",
		"all":                "p50,p95,p99,throughput,errorRate",
		"default":            "p50,throughput,errorRate",
		"rps":                "throughput",
	} {
		got, err := ParseMetrics(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if s := join2(got); s != want {
			t.Errorf("%q = %s, want %s", in, s, want)
		}
	}
	if _, err := ParseMetrics("p90"); err == nil || err.Error() != `unknown metric "p90": choose from p50, p95, p99, throughput, errorRate (or all)` {
		t.Fatalf("p90: %v", err)
	}
	if _, err := ParseMetrics(" , "); err == nil {
		t.Fatal("empty list accepted")
	}
}

func join2(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ","
		}
		out += v
	}
	return out
}
