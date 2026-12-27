package insights

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

func windows(n int, f func(i int) models.IntervalStat) []models.IntervalStat {
	var iv []models.IntervalStat
	for i := 0; i < n; i++ {
		x := f(i)
		x.T = float64(i + 1)
		iv = append(iv, x)
	}
	return iv
}

func TestLiveHint(t *testing.T) {
	steady := windows(5, func(int) models.IntervalStat { return models.IntervalStat{Requests: 1000, RPS: 1000, P50Ms: 1} })
	if h := LiveHint(Live{Intervals: steady, OpenModel: true, TargetRPS: 1000}); h != "" {
		t.Errorf("steady run: hint %q", h)
	}
	if h := LiveHint(Live{Intervals: steady[:1]}); h != "" {
		t.Errorf("one window: hint %q", h)
	}

	failing := windows(4, func(i int) models.IntervalStat {
		return models.IntervalStat{Requests: 1000, RPS: 1000, P50Ms: 1, Failed: int64(i * 40)}
	})
	h := LiveHint(Live{Intervals: failing, StatusCodes: map[int]int64{200: 3000, 503: 200}, Errors: map[string]int64{"timeout": 40}})
	if h != "errors rising: 12% failed in the last second (mostly HTTP 503)" {
		t.Errorf("errors: %q", h)
	}
	flat := windows(3, func(int) models.IntervalStat { return models.IntervalStat{Requests: 100, RPS: 100, Failed: 100} })
	if h := LiveHint(Live{Intervals: flat, Words: protowords.Of(models.TestConfig{Protocol: models.ProtocolGRPC}, nil, nil)}); !strings.HasPrefix(h, "errors failing: 100% failed") {
		t.Errorf("steady errors in gRPC words: %q", h)
	}

	behind := windows(4, func(int) models.IntervalStat { return models.IntervalStat{Requests: 400, RPS: 400, P50Ms: 1} })
	if h := LiveHint(Live{Intervals: behind, OpenModel: true, TargetRPS: 1000}); h != "below target: 400 of 1,000 req/s for 2 s; target or --max-in-flight too slow" {
		t.Errorf("behind: %q", h)
	}
	// a ramp climbs every second: no hint
	ramp := windows(4, func(i int) models.IntervalStat {
		return models.IntervalStat{Requests: int64(200 * (i + 1)), RPS: float64(200 * (i + 1)), P50Ms: 1}
	})
	if h := LiveHint(Live{Intervals: ramp, OpenModel: true, TargetRPS: 1000}); h != "" {
		t.Errorf("ramp: %q", h)
	}
	// closed loop has no target
	if h := LiveHint(Live{Intervals: behind}); h != "" {
		t.Errorf("closed: %q", h)
	}

	climb := windows(5, func(i int) models.IntervalStat {
		return models.IntervalStat{Requests: 1000, RPS: 1000, P50Ms: []float64{2, 2, 3, 5, 9}[i]}
	})
	if h := LiveHint(Live{Intervals: climb}); h != "latency climbing: p50 2.00 ms to 9.00 ms in 3 s; target may be saturating" {
		t.Errorf("climb: %q", h)
	}
	climb[3].P50Ms = 2.5 // not rising every second
	if h := LiveHint(Live{Intervals: climb}); h != "" {
		t.Errorf("dip: %q", h)
	}
}

func vsComparison() models.Comparison {
	return models.Comparison{
		Config: models.VsConfig{Rounds: 6, Alpha: 0.05, MinChange: 0.05},
		A:      models.VsSide{Label: "fast", Rounds: make([]models.RoundResult, 6)},
		B:      models.VsSide{Label: "slow", Rounds: make([]models.RoundResult, 6)},
		Metrics: []models.VsMetric{
			{Name: "p50", Unit: "ms", LowerIsBetter: true, A: 1, B: 1.05, Ratio: 1.05, CILow: 0.98, CIHigh: 1.1, P: 0.3},
			{Name: "p99", Unit: "ms", LowerIsBetter: true, A: 32.9, B: 35, Ratio: 1.064, CILow: 1.03, CIHigh: 1.09, P: 0.02, Significant: true, Better: "a",
				RoundsA: []float64{32, 33, 33.5, 32.8, 33.1, 32.9}, RoundsB: []float64{35, 34.8, 35.2, 35.1, 34.9, 35}},
			{Name: "throughput", Unit: "req/s", A: 1000, B: 1000, Ratio: 1, CILow: 0.99, CIHigh: 1.01, P: 0.9},
			{Name: "errorRate", Unit: "%", LowerIsBetter: true},
		},
	}
}

func TestReadComparison(t *testing.T) {
	c := vsComparison()
	got := ReadComparison(c)
	// The amounts are the per-round medians (32.95 vs 35), not the merged values.
	if got.Headline != "fast is 2.05 ms faster at p99 (5.9% lower), confident" || got.Noisy {
		t.Errorf("reading %+v", got)
	}

	// p well under 0.01 and a CI clear of the minimum change
	c.Metrics[1].P, c.Metrics[1].CILow, c.Metrics[1].CIHigh, c.Metrics[1].B, c.Metrics[1].Ratio = 0.002, 1.5, 1.8, 50, 1.6
	c.Metrics[1].RoundsB = []float64{50, 49.8, 50.2, 50.1, 49.9, 50}
	if got := ReadComparison(c); got.Confidence != "very confident" || !strings.Contains(got.Headline, "17.0 ms faster at p99 (34% lower)") {
		t.Errorf("very confident: %+v", got)
	}

	// B better on throughput
	c = vsComparison()
	c.Metrics[1].Significant, c.Metrics[1].Better = false, ""
	c.Metrics[2] = models.VsMetric{Name: "throughput", Unit: "req/s", A: 1000, B: 1500, Ratio: 1.5, CILow: 1.4, CIHigh: 1.6, P: 0.002, Significant: true, Better: "b"}
	if got := ReadComparison(c); got.Headline != "slow handles 500 req/s more (+50%), very confident" {
		t.Errorf("throughput: %+v", got)
	}

	// no significant difference, with noisy rounds
	c = vsComparison()
	c.Metrics[1].Significant, c.Metrics[1].Better, c.Metrics[1].P = false, "", 0.4
	c.Metrics[1].RoundsB = []float64{20, 50, 35, 60, 25, 40}
	got = ReadComparison(c)
	if got.Confidence != "not sure" || !strings.HasPrefix(got.Headline, "No clear winner at p99: fast and slow are 4.55 ms (12%) apart") {
		t.Errorf("no difference: %+v", got)
	}
	if !got.Noisy || !strings.Contains(got.Noise, "p99 of slow varied") || !strings.Contains(got.Noise, "--rounds") {
		t.Errorf("noise: %+v", got)
	}

	// tiny absolute difference
	c = vsComparison()
	c.Metrics[1].A, c.Metrics[1].B = 0.5, 0.56
	c.Metrics[1].RoundsA, c.Metrics[1].RoundsB = []float64{0.5, 0.5, 0.5}, []float64{0.56, 0.56, 0.56}
	if got := ReadComparison(c); !strings.Contains(got.Headline, "small in absolute terms") {
		t.Errorf("tiny: %+v", got)
	}

	// refusals: too few rounds, failures
	c = vsComparison()
	c.A.Rounds = c.A.Rounds[:2]
	if got := ReadComparison(c); got.Headline != "" {
		t.Errorf("2 rounds: %+v", got)
	}
	c = vsComparison()
	c.Metrics[3].B = 30
	if got := ReadComparison(c); got.Headline != "" {
		t.Errorf("failing side: %+v", got)
	}
}

func TestCV(t *testing.T) {
	if cv(nil) != 0 || cv([]float64{5}) != 0 || cv([]float64{2, 2, 2}) != 0 {
		t.Error("cv of constant or short input")
	}
	if v := cv([]float64{1, 3}); v < 0.70 || v > 0.71 {
		t.Errorf("cv = %v", v)
	}
}

// A spike round can make the merged p99 of the winner the larger one; the
// reading must not then say "X ms faster" from the merged values.
func TestReadComparisonUsesRoundMedians(t *testing.T) {
	c := vsComparison()
	c.Metrics[1].A, c.Metrics[1].B = 132, 54 // fast had one 400 ms round
	c.Metrics[1].RoundsA = []float64{30, 31, 400, 30, 32, 31}
	c.Metrics[1].RoundsB = []float64{50, 52, 54, 55, 51, 53}
	got := ReadComparison(c)
	if got.Headline != "fast is 21.5 ms faster at p99 (41% lower), confident" {
		t.Errorf("reading %+v", got)
	}
}
