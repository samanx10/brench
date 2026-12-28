package loadtest

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestParseArrival(t *testing.T) {
	for _, tc := range []struct{ in, want, err string }{
		{"", "", ""},
		{"uniform", "", ""},
		{" Poisson ", "poisson", ""},
		{"burst", "burst:10", ""},
		{"burst:25", "burst:25", ""},
		{"burst:1", "", ""},
		{"burst:0", "", "N from 1 to 10000"},
		{"burst:x", "", "N from 1 to 10000"},
		{"burst:10001", "", "N from 1 to 10000"},
		{"gaussian", "", "use uniform"},
	} {
		got, err := ParseArrival(tc.in)
		if (err == nil) != (tc.err == "") || err != nil && !strings.Contains(err.Error(), tc.err) || got != tc.want {
			t.Errorf("%q: got %q, %v; want %q, %q", tc.in, got, err, tc.want, tc.err)
		}
	}
}

// at and countBefore agree for every arrival process, with and without a
// ramp or stages: at(k) < t exactly for k < countBefore(t).
func TestArrivalScheduleConsistent(t *testing.T) {
	scheds := map[string]func() rateSchedule{
		"flat": func() rateSchedule { return newRateSchedule(500, 0) },
		"ramp": func() rateSchedule { return newRateSchedule(500, 2*time.Second) },
		"stages": func() rateSchedule {
			return newStagedSchedule([]models.Stage{{DurationSeconds: 1, Rate: 200}, {DurationSeconds: 2, Rate: 800}, {DurationSeconds: 1, Rate: 0}})
		},
	}
	for name, mk := range scheds {
		for _, spec := range []string{"", "poisson", "burst:7"} {
			s := mk()
			s.arr = newArrival(spec, 42)
			prev := time.Duration(-1)
			for k := int64(0); k < 1500; k++ {
				at := s.at(k)
				if at == math.MaxInt64 {
					break
				}
				if at < prev {
					t.Fatalf("%s %s: slot %d due %v before slot %d (%v)", name, spec, k, at, k-1, prev)
				}
				prev = at
				for _, d := range []time.Duration{0, 1, -1} {
					tt := at + d
					n := s.countBefore(tt)
					if n > 0 && s.at(n-1) >= tt || s.at(n) < tt {
						t.Fatalf("%s %s: countBefore(%v) = %d inconsistent with at", name, spec, tt, n)
					}
				}
			}
		}
	}
}

func TestPoissonArrivals(t *testing.T) {
	s := newRateSchedule(1000, 0)
	s.arr = newArrival("poisson", 7)
	const n = 200000
	var sum, sumSq float64
	zeroGaps := 0
	for k := int64(1); k <= n; k++ {
		g := (s.at(k) - s.at(k-1)).Seconds()
		sum += g
		sumSq += g * g
		if g == 0 {
			zeroGaps++
		}
	}
	mean := sum / n
	cv := math.Sqrt(sumSq/n-mean*mean) / mean
	// Exponential gaps: mean 1/rate, coefficient of variation 1.
	if math.Abs(mean-0.001) > 0.00002 || math.Abs(cv-1) > 0.02 {
		t.Fatalf("mean gap %.6fs (want 0.001), cv %.3f (want 1)", mean, cv)
	}
	if zeroGaps > 0 {
		t.Fatalf("%d gaps of exactly 0", zeroGaps)
	}
	// Counts per second spread like Poisson(1000): variance ~ mean.
	var cs []float64
	for sec := 0; sec < 150; sec++ {
		c := s.countBefore(time.Duration(sec+1)*time.Second) - s.countBefore(time.Duration(sec)*time.Second)
		cs = append(cs, float64(c))
	}
	m, v := meanVar(cs)
	if math.Abs(m-1000) > 15 || v < 600 || v > 1500 {
		t.Fatalf("per-second counts: mean %.1f, variance %.1f (want ~1000 each)", m, v)
	}
	// Same seed, same arrivals; another seed, others.
	s2 := newRateSchedule(1000, 0)
	s2.arr = newArrival("poisson", 7)
	s3 := newRateSchedule(1000, 0)
	s3.arr = newArrival("poisson", 8)
	if s2.at(12345) != s.at(12345) || s3.at(12345) == s.at(12345) {
		t.Fatal("poisson arrivals do not follow the seed")
	}
}

func meanVar(xs []float64) (float64, float64) {
	var s, ss float64
	for _, x := range xs {
		s += x
	}
	m := s / float64(len(xs))
	for _, x := range xs {
		ss += (x - m) * (x - m)
	}
	return m, ss / float64(len(xs)-1)
}

func TestBurstArrivals(t *testing.T) {
	s := newRateSchedule(100, 0)
	s.arr = newArrival("burst:5", 0)
	for k := int64(0); k < 20; k++ {
		want := time.Duration(k/5*5) * 10 * time.Millisecond
		if got := s.at(k); got != want {
			t.Fatalf("slot %d at %v, want %v", k, got, want)
		}
	}
	if n := s.countBefore(time.Second); n != 100 {
		t.Fatalf("a second of burst:5 at 100/s holds %d slots, want 100", n)
	}
}

func TestArrivalSeed(t *testing.T) {
	if arrivalSeed(5, true, 9) != 5 {
		t.Fatal("the config's seed wins")
	}
	if a, b := arrivalSeed(0, true, 9), arrivalSeed(0, true, 9); a != b || a == 0 || a == 9 {
		t.Fatalf("--seed derives a fixed, distinct seed: %d %d", a, b)
	}
	if arrivalSeed(0, false, 0) == 0 {
		t.Fatal("random seed is never 0")
	}
}

func TestArrivalValidation(t *testing.T) {
	base := models.TestConfig{URL: "https://example.com", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5}
	closed := base
	closed.Arrival = "poisson"
	if err := ValidateConfig(closed, models.DefaultLimits()); err == nil || !strings.Contains(err.Error(), "add --rate") {
		t.Fatalf("poisson on a closed loop: %v", err)
	}
	bad := base
	bad.RequestsPerSecond, bad.Arrival = 10, "zipf"
	if err := ValidateConfig(bad, models.DefaultLimits()); err == nil || !strings.Contains(err.Error(), "--arrival") {
		t.Fatalf("bad arrival: %v", err)
	}
	uni := base
	uni.Arrival = "uniform" // the default: fine anywhere
	if err := ValidateConfig(uni, models.DefaultLimits()); err != nil {
		t.Fatal(err)
	}
}

// A poisson run sends the scheduled number of requests, measures latency
// from each arrival's due time, and records the seed it used.
func TestPoissonRun(t *testing.T) {
	srv := newTraceServer(t)
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 300, TimeoutSeconds: 5, Arrival: "poisson", ArrivalSeed: 99}
	fr := runEngine(t, cfg)
	s := newRateSchedule(300, 0)
	s.arr = newArrival("poisson", 99)
	want := s.countBefore(2 * time.Second)
	if got := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; got != want {
		t.Fatalf("sent %d + dropped %d, the schedule has %d", fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations, want)
	}
	if fr.Test.Config.Arrival != "poisson" || fr.Test.Config.ArrivalSeed != 99 || fr.Omission == nil || !fr.Omission.Corrected {
		t.Fatalf("config %+v omission %+v", fr.Test.Config, fr.Omission)
	}
	// Without a seed the engine picks one and records it.
	cfg.ArrivalSeed = 0
	cfg.DurationSeconds = 1
	if fr := runEngine(t, cfg); fr.Test.Config.ArrivalSeed == 0 {
		t.Fatal("the seed used is not recorded")
	}
}

func BenchmarkScheduleAtPoisson(b *testing.B) {
	s := newRateSchedule(10000, 0)
	s.arr = newArrival("poisson", 1)
	var k int64
	for b.Loop() {
		_ = s.at(k)
		k++
	}
}

// -n with burst arrivals: N that is not a multiple of the burst still sends
// exactly N. Slots 5 and 6 of burst:5 at 50/s share the 0.1 s instant with
// slots 7-9, so the window must not end at that instant (it ended there and
// 7 requests became 5, none reported dropped); it ends when the next
// group would have been due.
func TestMaxRequestsWithBurstArrivals(t *testing.T) {
	cfg := models.TestConfig{DurationSeconds: 5, RequestsPerSecond: 50, Executor: models.ExecutorConstantRate, Arrival: "burst:5"}
	for _, tc := range []struct {
		n    int64
		want time.Duration
	}{{5, 100 * time.Millisecond}, {7, 200 * time.Millisecond}, {10, 200 * time.Millisecond}, {11, 300 * time.Millisecond}} {
		if got := CountDuration(cfg, tc.n); got != tc.want {
			t.Errorf("CountDuration(%d) = %v, want %v", tc.n, got, tc.want)
		}
	}
	srv := okServer(t)
	cfg.URL, cfg.TimeoutSeconds, cfg.MaxInFlight = srv.URL, 5, 20
	fr, _ := runWithOptions(t, cfg, func(e *Engine) { e.SetMaxRequests(7) })
	if sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; sent != 7 {
		t.Fatalf("-n 7 burst:5: sent %d + dropped %d, want 7", fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations)
	}
	if fr.DurationSec != 0.2 || fr.Test.Status != models.StatusCompleted {
		t.Fatalf("window %vs status %s, want 0.2 s completed", fr.DurationSec, fr.Test.Status)
	}
	// The target is what the schedule asked for in that window (7 in
	// 0.2 s), not the 50/s rate the run would then seem to miss.
	if fr.TargetRPS != 35 {
		t.Fatalf("target %v req/s, want 35", fr.TargetRPS)
	}
}
