package loadtest

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// perSecond counts a schedule's slots in each whole second up to secs.
func perSecond(s rateSchedule, secs int) []int64 {
	out := make([]int64, secs)
	for w := range out {
		out[w] = s.countBefore(time.Duration(w+1)*time.Second) - s.countBefore(time.Duration(w)*time.Second)
	}
	return out
}

func TestShareSlotsAddUpToTheSchedule(t *testing.T) {
	// The Sprint 10 schedule 2s:500,1s:0 is 125/375/250 per second. Split
	// across 2, 3 and 7 engines the shares' slots add up to exactly that,
	// every second, and together they are the full schedule's slots.
	stages := []models.Stage{{DurationSeconds: 2, Rate: 500}, {DurationSeconds: 1, Rate: 0}}
	full := newStagedSchedule(stages)
	if got := perSecond(full, 3); !slices.Equal(got, []int64{125, 375, 250}) {
		t.Fatalf("full schedule per second %v", got)
	}
	for _, n := range []int64{2, 3, 7} {
		sum := make([]int64, 3)
		var all []time.Duration
		for i := range n {
			s := full
			s.shareIdx, s.shareOf = i, n
			for w, c := range perSecond(s, 3) {
				sum[w] += c
			}
			for k := int64(0); s.at(k) != math.MaxInt64; k++ {
				all = append(all, s.at(k))
				if s.countBefore(s.at(k)) != k || s.countBefore(s.at(k)+1) != k+1 {
					t.Fatalf("share %d/%d: at(%d) disagrees with countBefore", i, n, k)
				}
			}
		}
		if !slices.Equal(sum, []int64{125, 375, 250}) {
			t.Fatalf("%d shares per second %v, want 125/375/250", n, sum)
		}
		slices.Sort(all)
		for k, at := range all {
			if at != full.at(int64(k)) {
				t.Fatalf("%d shares: slot %d at %v, full schedule %v", n, k, at, full.at(int64(k)))
			}
		}
	}
}

func TestCountLimitEndsTheSchedule(t *testing.T) {
	cfg := models.TestConfig{RequestsPerSecond: 100, DurationSeconds: 3}
	if d := CountDuration(cfg, 250); d != 2500*time.Millisecond {
		t.Fatalf("250 at 100/s takes %v, want 2.5s", d)
	}
	if d := CountDuration(cfg, 300); d != 3*time.Second {
		t.Fatalf("300 at 100/s takes %v, want 3s", d)
	}
	// With a 1 s warmup the count is of measured slots.
	w := cfg
	w.WarmupSeconds = 1
	if d := CountDuration(w, 250); d != 2500*time.Millisecond {
		t.Fatalf("warmup: %v", d)
	}
	// A ramp: 0 -> 100 over 2 s is 100 slots, then 100/s.
	r := cfg
	r.RampUpSeconds = 2
	if d := CountDuration(r, 150); d != 2500*time.Millisecond {
		t.Fatalf("ramp: %v", d)
	}
	s := newRateSchedule(100, 0)
	s.limit = 250
	if got := perSecond(s, 4); !slices.Equal(got, []int64{100, 100, 50, 0}) {
		t.Fatalf("limited schedule per second %v", got)
	}
	if s.at(249) == math.MaxInt64 || s.at(250) != math.MaxInt64 {
		t.Fatal("slot 250 must be the first that is never due")
	}
	if d := CountDuration(models.TestConfig{}, 5); d != math.MaxInt64 {
		t.Fatalf("no rate: %v", d)
	}
}

func TestCountAtRateEngineRun(t *testing.T) {
	// -n 250 --rate 100: exactly 250 measured requests in 2.5 s, windows
	// 100/100/50 with the half second's throughput still 100/s.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 3, RequestsPerSecond: 100, Executor: models.ExecutorConstantRate, TimeoutSeconds: 5}
	e := NewEngine("n", cfg, testLimits())
	e.SetMaxRequests(250)
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 15*time.Second)
	fr := e.FinalResult()
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %s", fr.Test.Status)
	}
	if sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; sent != 250 {
		t.Fatalf("sent + dropped = %d, want 250", sent)
	}
	if fr.DurationSec != 2.5 {
		t.Fatalf("measured %vs, want 2.5", fr.DurationSec)
	}
	if fr.TargetRPS != 100 {
		t.Fatalf("target %v", fr.TargetRPS)
	}
	if len(fr.Intervals) != 3 {
		t.Fatalf("%d windows, want 3", len(fr.Intervals))
	}
	want := []int64{100, 100, 50}
	for i, iv := range fr.Intervals {
		if got := iv.Requests + iv.Dropped; got != want[i] {
			t.Fatalf("window %d: %d sent + dropped, want %d (%+v)", i, got, want[i], fr.Intervals)
		}
	}
	last := fr.Intervals[2]
	if last.T != 2.5 {
		t.Fatalf("last window ends at %v, want 2.5", last.T)
	}
	if last.Dropped == 0 && last.RPS != 100 {
		t.Fatalf("last half second: %v req/s, want 100", last.RPS)
	}
}

func TestWorkerSpans(t *testing.T) {
	// 0 -> 4 workers over 2 s, hold 2 s, 4 -> 0 over 2 s.
	stages := []models.Stage{{DurationSeconds: 2, Workers: 4}, {DurationSeconds: 2, Workers: 4}, {DurationSeconds: 2, Workers: 0}}
	s := time.Second
	for g, want := range [][]workSpan{
		{{0, 6 * s}},
		{{s / 2, 5500 * time.Millisecond}},
		{{s, 5 * s}},
		{{1500 * time.Millisecond, 4500 * time.Millisecond}},
	} {
		if got := workerSpans(stages, g); !slices.Equal(got, want) {
			t.Errorf("worker %d: %v, want %v", g, got, want)
		}
	}
	if got := workerSpans(stages, 4); len(got) != 0 {
		t.Errorf("worker 4 never runs: %v", got)
	}
	// A dip: 4w, then down to 1w, then back to 3w.
	dip := []models.Stage{{DurationSeconds: 1, Workers: 4}, {DurationSeconds: 1, Workers: 4}, {DurationSeconds: 3, Workers: 1}, {DurationSeconds: 2, Workers: 3}}
	if got := workerSpans(dip, 2); !slices.Equal(got, []workSpan{{s / 2, 4 * s}, {6 * s, 7 * s}}) {
		t.Errorf("dip worker 2: %v", got)
	}

	// Average workers per window, whole and in two or three shares.
	cfg := models.TestConfig{Stages: stages, Workers: 4, Executor: models.ExecutorClosed}
	want := []float64{1.5, 3.5, 4, 4, 3.5, 1.5}
	for _, n := range []int{1, 2, 3} {
		sum := make([]float64, 6)
		for i := range n {
			e := &Engine{}
			e.SetShare(i, n)
			e.workerSpans = make([][]workSpan, e.localWorkers(cfg.Workers))
			for j := range e.workerSpans {
				e.workerSpans[j] = workerSpans(stages, e.globalWorker(j))
			}
			for w := range sum {
				sum[w] += e.windowWorkers(int64(w), time.Second)
			}
		}
		for w := range sum {
			if math.Abs(sum[w]-want[w]) > 1e-9 {
				t.Fatalf("%d shares: workers per window %v, want %v", n, sum, want)
			}
		}
	}
}

func TestWorkerStagedEngineRun(t *testing.T) {
	// 0 -> 4 workers over 1 s, hold 1 s, 4 -> 0 over 1 s. The server sees
	// one worker at first, all four in the middle, one at the end.
	var cur atomic.Int64
	var mu sync.Mutex
	var start time.Time
	type seen struct {
		at   time.Duration
		conc int64
	}
	var log []seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := cur.Add(1)
		defer cur.Add(-1)
		mu.Lock()
		if start.IsZero() {
			start = time.Now()
		}
		log = append(log, seen{time.Since(start), c})
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 3, Workers: 4, Executor: models.ExecutorClosed, TimeoutSeconds: 5,
		Stages: []models.Stage{{DurationSeconds: 1, Workers: 4}, {DurationSeconds: 1, Workers: 4}, {DurationSeconds: 1, Workers: 0}}}
	fr := runEngine(t, cfg)
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %s %s", fr.Test.Status, fr.Test.Error)
	}
	var got []float64
	for _, iv := range fr.Intervals {
		got = append(got, iv.Workers)
		if iv.Requests == 0 {
			t.Fatalf("a window without requests: %+v", fr.Intervals)
		}
	}
	if !slices.Equal(got, []float64{2.5, 4, 2.5}) {
		t.Fatalf("workers per window %v, want 2.5/4/2.5", got)
	}
	mu.Lock()
	defer mu.Unlock()
	var peak int64
	for _, s := range log {
		peak = max(peak, s.conc)
		if s.at < 200*time.Millisecond && s.conc > 1 {
			t.Fatalf("%d requests at once %v in: worker 1 starts at 250ms", s.conc, s.at)
		}
		if s.at > 2850*time.Millisecond && s.conc > 1 {
			t.Fatalf("%d requests at once %v in: only worker 0 runs after 2.75s", s.conc, s.at)
		}
	}
	if peak != 4 {
		t.Fatalf("peak concurrency %d, want 4", peak)
	}
}

func TestValidateWorkerStages(t *testing.T) {
	base := models.TestConfig{URL: "http://127.0.0.1/", DurationSeconds: 3, Workers: 10, Executor: models.ExecutorClosed, TimeoutSeconds: 5,
		Stages: []models.Stage{{DurationSeconds: 1, Workers: 5}, {DurationSeconds: 2, Workers: 10}}}
	if err := ValidateConfig(base, testLimits()); err != nil {
		t.Fatal(err)
	}
	for want, mod := range map[string]func(c *models.TestConfig){
		"mix rates and workers": func(c *models.TestConfig) { c.Stages[0].Rate = 3 },
		"highest stage has 10":  func(c *models.TestConfig) { c.Workers = 4 },
		"caps the closed loop":  func(c *models.TestConfig) { c.RequestsPerSecond = -5 },
		"drop --executor":       func(c *models.TestConfig) { c.Executor = models.ExecutorConstantRate },
		"0 workers": func(c *models.TestConfig) {
			c.Stages = []models.Stage{{DurationSeconds: 3}}
		},
		"add up to": func(c *models.TestConfig) { c.DurationSeconds = 9 },
	} {
		c := base
		c.Stages = append([]models.Stage(nil), base.Stages...)
		mod(&c)
		err := validateStages(c)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error with %q, got %v", want, err)
		}
	}
}
