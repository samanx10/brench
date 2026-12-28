package loadtest

import (
	"context"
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
	// Every slot is sent or reported dropped. A quiet machine sends all 600;
	// a starved one can leave the last few unsent when the window closes,
	// and those must be the tail of the schedule, never slots in between.
	sent, dropped := fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations
	if sent+dropped != 600 {
		t.Fatalf("sent %d + dropped %d, want 600 slots", sent, dropped)
	}
	assertDropsAreTail(t, fr, 300)
	if dropped > 0 {
		t.Logf("%d of 600 slots dropped: the senders were not scheduled in time", dropped)
	}
	if fr.Throughput != float64(sent)/2 || fr.TargetRPS != 300 {
		t.Fatalf("throughput %v (sent %d in 2 s) target %v", fr.Throughput, sent, fr.TargetRPS)
	}
	if fr.ServiceTime == nil || fr.ServiceTime.Count != sent {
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
			sleepCtx(r, 300*time.Millisecond-phase)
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
	// Whether the senders catch up after each stall depends on the machine:
	// 4 senders must clear ~300 queued slots plus new ones in 700 ms (about
	// 1,430 req/s), and a CPU-starved box can manage a few hundred, whatever
	// the service time says (seen: 610 sent in 3 s with service p50 0.15 ms,
	// because the senders were not scheduled). The old bound on the drop
	// count therefore failed under load. What load cannot change is how
	// slots are dropped: in order, only the ones still unsent when the
	// window ended. So every window before the first one with drops sent all
	// its slots, and no window after it sent any.
	assertDropsAreTail(t, fr, 1000)
	if dropped > 0 {
		t.Logf("%d slots dropped: the senders could not catch up on this machine; max queue delay %.0f ms", dropped, fr.Omission.MaxQueueDelayMs)
	}
	corrected, service := fr.Latency.P99, fr.ServiceTime.P99
	if corrected < 200 {
		t.Fatalf("corrected p99 %.1f ms: queueing during the 300 ms stalls was not counted", corrected)
	}
	// Corrected latency includes service time, so it can never be lower. The
	// gap is the queueing the stalls caused; it is large unless the senders
	// themselves were starved (drops), when service time also holds the time
	// the generator was not scheduled.
	if service > corrected {
		t.Fatalf("service p99 %.1f ms above corrected p99 %.1f ms", service, corrected)
	}
	if dropped == 0 && service > corrected/2 {
		t.Fatalf("service p99 %.1f ms should be far below corrected p99 %.1f ms", service, corrected)
	}
}

func TestConstantRateDropsWhatItCannotSend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sleepCtx(r, 500*time.Millisecond)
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
	// Every slot is sent or reported dropped, even on a starved machine
	// (seen: 85 sent); the ramp's slot count is what the schedule decides.
	if sent, dropped := fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations; sent+dropped != 400 || sent == 0 {
		t.Fatalf("sent %d + dropped %d, want 400 slots", sent, dropped)
	}
}

func TestConstantRateWarmupSlotsNotRecorded(t *testing.T) {
	srv := okServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, WarmupSeconds: 1, RequestsPerSecond: 100, Workers: 5, TimeoutSeconds: 5})
	// Only the 100 measured slots are recorded (sent or dropped); none of
	// the warmup's 100.
	if sent, dropped := fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations; sent+dropped != 100 || sent == 0 {
		t.Fatalf("recorded %d + dropped %d, want the 100 measured slots only", sent, dropped)
	}
}

func TestConstantRateMarksBackloggedSlots(t *testing.T) {
	start := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if phase := time.Since(start) % time.Second; phase < 300*time.Millisecond {
			sleepCtx(r, 300*time.Millisecond-phase)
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

// TestDrainCutRequestsAreCounted: a request still in flight when the drain
// grace runs out (it can on a starved machine, where the request timeout
// fires late) used to vanish: neither a request nor a dropped slot. It is now
// a failure with its own category, so sent + dropped still covers every slot.
func TestDrainCutRequestsAreCounted(t *testing.T) {
	defer func(d time.Duration) { drainSlack = d }(drainSlack)
	drainSlack = -2 * time.Second // grace = 3 s timeout - 2 s: cut at window end + 1 s
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sleepCtx(r, 4*time.Second)
	}))
	defer srv.Close()
	// One sender, 10 slots in 1 s: slot 0 holds it until the cut, the other
	// nine are never sent (dropped).
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, RequestsPerSecond: 10, MaxInFlight: 1, TimeoutSeconds: 3})
	sent, dropped := fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations
	if sent+dropped != 10 || fr.Errors[errCutOff] != 1 {
		t.Fatalf("sent %d + dropped %d of 10 slots, errors %v", sent, dropped, fr.Errors)
	}
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %s", fr.Test.Status)
	}
}

// assertDropsAreTail checks how a constant-rate run dropped slots: in order,
// only those still unsent when the window ended. Every window before the
// first one with drops sent all perWindow slots, and none after it sent any.
func assertDropsAreTail(t *testing.T, fr models.FinalResult, perWindow int64) {
	t.Helper()
	first := -1
	for w, iv := range fr.Intervals {
		if iv.Requests+iv.Dropped != perWindow {
			t.Fatalf("window %d: sent %d + dropped %d of %d slots", w+1, iv.Requests, iv.Dropped, perWindow)
		}
		if first < 0 && iv.Dropped > 0 {
			first = w
		} else if first >= 0 && iv.Requests > 0 {
			t.Fatalf("window %d sent %d requests after window %d dropped slots: drops must be the tail of the schedule (%+v)", w+1, iv.Requests, first+1, fr.Intervals)
		}
	}
}

// The live target rate (the live dashboard's "target", the Prometheus
// brench_target_rate gauge) follows a --ramp as it follows stages: 1 s
// into a 4 s ramp to 100/s the schedule asks for 25/s, not 100.
func TestLiveTargetFollowsRamp(t *testing.T) {
	cfg := models.TestConfig{RequestsPerSecond: 100, RampUpSeconds: 4, Executor: models.ExecutorConstantRate}
	e := &Engine{sched: newRateSchedule(100, 4*time.Second)}
	e.runStart = time.Now()
	for _, tc := range []struct {
		at   time.Duration
		want float64
	}{{0, 0}, {time.Second, 25}, {3 * time.Second, 75}, {4 * time.Second, 100}, {10 * time.Second, 100}} {
		if got := e.liveTargetRPS(cfg, e.runStart.Add(tc.at)); got != tc.want {
			t.Errorf("%v into the ramp: target %v, want %v", tc.at, got, tc.want)
		}
	}
}
