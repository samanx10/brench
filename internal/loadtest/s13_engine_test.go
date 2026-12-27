package loadtest

import (
	"math"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestProcessCPUAdvances(t *testing.T) {
	a, ok := processCPU()
	if !ok {
		if runtime.GOOS == "windows" || runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
			t.Fatal("process CPU time not available")
		}
		t.Skip("no process times on " + runtime.GOOS)
	}
	// Burn ~100 ms of CPU.
	x := 0.0
	for start := time.Now(); time.Since(start) < 100*time.Millisecond; {
		for i := range 1000 {
			x += math.Sqrt(float64(i))
		}
	}
	b, _ := processCPU()
	if b-a < 30*time.Millisecond || x == 0 {
		t.Fatalf("CPU time grew %v over 100 ms of spinning", b-a)
	}
}

func TestCPUPercent(t *testing.T) {
	cpus := float64(min(runtime.GOMAXPROCS(0), runtime.NumCPU()))
	t0 := time.Unix(100, 0)
	s := func(at time.Duration, cpu time.Duration) cpuSample {
		return cpuSample{at: t0.Add(at), cpu: cpu, ok: true}
	}
	// Half of every CPU for 2 s.
	if got, want := cpuPercent(s(0, 0), s(2*time.Second, time.Duration(cpus)*time.Second)), 50.0; got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
	// Never over 100 (clock granularity).
	if got := cpuPercent(s(0, 0), s(time.Second, time.Duration(cpus+1)*time.Second)); got != 100 {
		t.Fatalf("got %v, want 100", got)
	}
	// Too short, missing or backwards: not measured.
	for _, c := range [][2]cpuSample{
		{s(0, 0), s(400*time.Millisecond, time.Second)},
		{{}, s(time.Second, time.Second)},
		{s(0, time.Second), s(time.Second, 0)},
	} {
		if got := cpuPercent(c[0], c[1]); got != 0 {
			t.Fatalf("%+v: got %v, want 0", c, got)
		}
	}
}

// The engine records its process's CPU over the measured window
// (environment.clientCpuPct), also when -n ends the run early.
func TestEngineRecordsClientCPU(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer srv.Close()
	if _, ok := processCPU(); !ok {
		t.Skip("no process times on " + runtime.GOOS)
	}
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5})
	if p := fr.Environment.ClientCPUPct; p <= 0 || p > 100 {
		t.Fatalf("clientCpuPct %v, want 0 < p <= 100", p)
	}
	// A run that ends long before its duration still measures its window
	// (when the window lasts long enough to measure). The process's CPU
	// counts, the test server's included: each request spins for 3 ms, so
	// the 80 requests use about 240 ms of CPU, far above the 15.6 ms tick of
	// Windows process times (with a no-op handler they used less than one
	// tick and the share rounded to 0, which the engine rightly omits).
	spin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for end := time.Now().Add(3 * time.Millisecond); time.Now().Before(end); {
		}
	}))
	defer spin.Close()
	cfg := models.TestConfig{URL: spin.URL, DurationSeconds: 30, Workers: 1, TimeoutSeconds: 5, MaxInFlight: 1}
	cfg.Executor, cfg.RequestsPerSecond = models.ExecutorConstantRate, 100
	fr, _ = runWithOptions(t, cfg, func(e *Engine) { e.SetMaxRequests(80) })
	// The 80th slot is due at 0.79 s; the upper bound only has to show the
	// window ended with the count, not at the 30 s duration (a throttled CI
	// runner can hold the last request for a few hundred ms).
	if fr.DurationSec < 0.7 || fr.DurationSec > 5 {
		t.Fatalf("window %vs, want about 0.8 (and far below the 30 s duration)", fr.DurationSec)
	}
	if p := fr.Environment.ClientCPUPct; p <= 0 || p > 100 {
		t.Fatalf("-n run: clientCpuPct %v", p)
	}
}

// -n with rate stages: the schedule ends after n slots; the duration stays
// the stages'. 1s:40,1s:40 schedules 20 then 40: slot 30 is due at 1.25 s.
func TestMaxRequestsWithRateStages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 40, Executor: models.ExecutorConstantRate, TimeoutSeconds: 5, MaxInFlight: 50,
		Stages: []models.Stage{{DurationSeconds: 1, Rate: 40}, {DurationSeconds: 1, Rate: 40}}}
	if got := CountDuration(cfg, 30); got != 1250*time.Millisecond {
		t.Fatalf("CountDuration(30) = %v, want 1.25s", got)
	}
	if got := StagedSlots(cfg.Stages); got != 60 {
		t.Fatalf("StagedSlots = %d, want 60", got)
	}
	// Every slot the stages have: the run is the stages.
	if got := CountDuration(cfg, 60); got != 2*time.Second {
		t.Fatalf("CountDuration(60) = %v, want 2s", got)
	}
	if got := CountDuration(cfg, 61); got != math.MaxInt64 {
		t.Fatalf("CountDuration(61) = %v, want never", got)
	}
	fr, _ := runWithOptions(t, cfg, func(e *Engine) { e.SetMaxRequests(30) })
	if sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; sent != 30 {
		t.Fatalf("sent + dropped = %d, want 30", sent)
	}
	if fr.DurationSec != 1.25 || fr.Test.Status != models.StatusCompleted || len(fr.Intervals) != 2 {
		t.Fatalf("window %vs, status %s, %d windows", fr.DurationSec, fr.Test.Status, len(fr.Intervals))
	}
	if a, b := fr.Intervals[0], fr.Intervals[1]; a.Requests+a.Dropped != 20 || b.Requests+b.Dropped != 10 {
		t.Fatalf("windows %+v", fr.Intervals)
	}
	// The target is what the schedule asked for over the window: 30 in 1.25 s.
	if fr.TargetRPS != 24 {
		t.Fatalf("target %v, want 24", fr.TargetRPS)
	}
}

// Worker stages with a rate cap (--max-rate): the workers follow the
// stages and together never send faster than the cap.
func TestWorkerStagesWithRateCap(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 2, Workers: 4, Executor: models.ExecutorClosed, RequestsPerSecond: 50, TimeoutSeconds: 5,
		Stages: []models.Stage{{DurationSeconds: 1, Workers: 4}, {DurationSeconds: 1, Workers: 4}}}
	if err := ValidateConfig(cfg, testLimits()); err != nil {
		t.Fatal(err)
	}
	fr := runEngine(t, cfg)
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %s: %s", fr.Test.Status, fr.Test.Error)
	}
	// Without the cap a loopback target takes thousands per second.
	if n := fr.Metrics.TotalRequests; n < 60 || n > 103 {
		t.Fatalf("%d requests in 2 s at a cap of 50/s", n)
	}
	for _, iv := range fr.Intervals {
		if iv.Requests > 52 {
			t.Fatalf("window %+v over the cap", iv)
		}
	}
	if got := []float64{fr.Intervals[0].Workers, fr.Intervals[1].Workers}; got[0] != 2.5 || got[1] != 4 {
		t.Fatalf("scheduled workers %v, want 2.5/4", got)
	}
	// And -n on worker stages: the count ends the run.
	cfg.RequestsPerSecond = 0
	fr, _ = runWithOptions(t, cfg, func(e *Engine) { e.SetMaxRequests(25) })
	if fr.Metrics.TotalRequests != 25 || fr.Test.Status != models.StatusCompleted || fr.DurationSec >= 2 {
		t.Fatalf("%d requests, status %s, %vs", fr.Metrics.TotalRequests, fr.Test.Status, fr.DurationSec)
	}
}
