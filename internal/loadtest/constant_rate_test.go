package loadtest

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestConstantRateSendsEverySlot(t *testing.T) {
	srv := okServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 300, Workers: 20, TimeoutSeconds: 5})
	if fr.Test.Config.Executor != models.ExecutorConstantRate || fr.Test.Config.MaxInFlight != 20 {
		t.Fatalf("rate > 0 must default to constant-rate with maxInFlight = workers: %+v", fr.Test.Config)
	}
	if fr.Metrics.TotalRequests != 600 || fr.Metrics.DroppedIterations != 0 {
		t.Fatalf("sent %d (dropped %d), want exactly 600 slots", fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations)
	}
	if fr.Throughput != 300 || fr.TargetRPS != 300 {
		t.Fatalf("throughput %v target %v", fr.Throughput, fr.TargetRPS)
	}
	if fr.ServiceTime == nil || fr.ServiceTime.Count != 600 {
		t.Fatalf("service time missing: %+v", fr.ServiceTime)
	}
}

// TestConstantRateCountsQueueing is the coordinated-omission test in
// miniature: the target stalls for 300 ms at the start of every second and
// only 4 requests may be in flight, so most arrivals during a stall wait for a
// sender. Their latency must be counted from when they were due.
func TestConstantRateCountsQueueing(t *testing.T) {
	start := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if phase := time.Since(start) % time.Second; phase < 300*time.Millisecond {
			time.Sleep(300*time.Millisecond - phase)
		}
	}))
	defer srv.Close()
	// 1000 rps x 3 s: ~900 arrivals queue behind the stalls, but only the 4
	// requests in flight when each stall begins (12 of 3000) have a slow
	// service time.
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 3, RequestsPerSecond: 1000, MaxInFlight: 4, Workers: 1, TimeoutSeconds: 5})
	// Every slot is accounted for. A loaded machine may drop a handful of
	// slots (they are reported, never hidden), but queueing must be measured,
	// not turned into drops.
	sent, dropped := fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations
	if sent+dropped != 3000 {
		t.Fatalf("sent %d + dropped %d of 3000 slots", sent, dropped)
	}
	// After each stall the 4 senders must clear ~300 queued slots plus the
	// new ones in 700 ms: about 1,430 req/s, or one request per 2.8 ms per
	// sender. A loaded machine whose loopback round trip is slower than that
	// cannot catch up and must drop (and report) slots; that is the engine
	// being honest, not losing queueing. Hold the drop bound only when the
	// measured service time shows the senders had the capacity.
	capacity := 4 / (math.Max(fr.ServiceTime.P50, 0.001) / 1000) // req/s the 4 senders can do
	if capacity >= 1.5*1000/0.7 && dropped > 30 {
		t.Fatalf("sent %d + dropped %d of 3000 slots with sender capacity %.0f req/s", sent, dropped, capacity)
	} else if dropped > 30 {
		t.Logf("%d slots dropped: service p50 %.2f ms gives the senders only %.0f req/s, below the ~1,430 req/s catch-up rate", dropped, fr.ServiceTime.P50, capacity)
	}
	corrected, service := fr.Latency.P99, fr.ServiceTime.P99
	if corrected < 200 {
		t.Fatalf("corrected p99 %.1f ms: queueing during the 300 ms stalls was not counted", corrected)
	}
	if service > corrected/2 {
		t.Fatalf("service p99 %.1f ms should be far below corrected p99 %.1f ms", service, corrected)
	}
}

func TestConstantRateDropsWhatItCannotSend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	defer srv.Close()
	// 2 senders x 2 req/s each = ~4 req/s of capacity against 50 req/s of arrivals.
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 50, MaxInFlight: 2, TimeoutSeconds: 5})
	sent, dropped := fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations
	if sent+dropped != 100 {
		t.Fatalf("sent %d + dropped %d != 100 scheduled slots", sent, dropped)
	}
	if dropped < 80 {
		t.Fatalf("dropped %d, want most of the 100 slots", dropped)
	}
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %s", fr.Test.Status)
	}
}

func TestConstantRateRamp(t *testing.T) {
	srv := okServer(t)
	// 2 s ramp to 200 rps then 1 s flat: 200 + 200 slots.
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 3, RampUpSeconds: 2, RequestsPerSecond: 200, Workers: 10, TimeoutSeconds: 5})
	if fr.Metrics.TotalRequests != 400 {
		t.Fatalf("sent %d, want 400", fr.Metrics.TotalRequests)
	}
}

func TestConstantRateWarmupSlotsNotRecorded(t *testing.T) {
	srv := okServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, WarmupSeconds: 1, RequestsPerSecond: 100, Workers: 5, TimeoutSeconds: 5})
	if fr.Metrics.TotalRequests != 100 {
		t.Fatalf("recorded %d, want the 100 measured slots only", fr.Metrics.TotalRequests)
	}
}

func TestConstantRateMarksBackloggedSlots(t *testing.T) {
	start := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if phase := time.Since(start) % time.Second; phase < 300*time.Millisecond {
			time.Sleep(300*time.Millisecond - phase)
		}
	}))
	defer srv.Close()
	e := NewEngine("b", models.TestConfig{URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 500, MaxInFlight: 2, TimeoutSeconds: 5}, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 10*time.Second)
	tt := e.rec.totals()
	// ~150 of every 500 arrivals land in a stall with both senders stuck.
	if tt.backlogged < 200 || tt.backlogged > tt.lateStarts {
		t.Fatalf("backlogged %d, late starts %d", tt.backlogged, tt.lateStarts)
	}
	if v := e.FinalResult().Omission.Verdict; !strings.HasPrefix(v, "Users waited") {
		t.Fatalf("verdict %q", v)
	}
}
