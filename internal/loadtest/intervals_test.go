package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func sumIntervals(iv []models.IntervalStat) (req, dropped int64) {
	for _, s := range iv {
		req += s.Requests
		dropped += s.Dropped
	}
	return
}

func TestIntervalsConstantRateAreFlatAndComplete(t *testing.T) {
	srv := okServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 3, RequestsPerSecond: 250, Workers: 10, TimeoutSeconds: 5})
	if len(fr.Intervals) != 3 {
		t.Fatalf("%d intervals, want 3", len(fr.Intervals))
	}
	for i, iv := range fr.Intervals {
		if iv.T != float64(i+1) || iv.Requests != 250 || iv.RPS != 250 || iv.OK != 250 || iv.Dropped != 0 {
			t.Fatalf("interval %d: %+v (want t=%d, 250 requests: windows are per second, not cumulative)", i, iv, i+1)
		}
		if iv.P99Ms <= 0 || iv.MaxMs < iv.P99Ms || iv.P99Ms < iv.P50Ms {
			t.Fatalf("interval %d latency: %+v", i, iv)
		}
	}
	if fr.Metrics.Interval == nil || *fr.Metrics.Interval != fr.Intervals[2] {
		t.Fatalf("final snapshot interval %+v", fr.Metrics.Interval)
	}
}

func TestIntervalsClosedSumToTotal(t *testing.T) {
	srv := okServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 2, Workers: 4, TimeoutSeconds: 5})
	req, _ := sumIntervals(fr.Intervals)
	if len(fr.Intervals) != 2 || req != fr.Metrics.TotalRequests {
		t.Fatalf("%d intervals with %d requests, total %d", len(fr.Intervals), req, fr.Metrics.TotalRequests)
	}
}

func TestIntervalsShowAStall(t *testing.T) {
	// At 100 req/s the slots of the second window are the 100th to 199th
	// requests. The target holds requests 105 to 199 (in arrival order) for
	// 600 ms. Choosing them by arrival order, not by a clock, keeps the stall
	// in the second window however late a loaded machine starts or sends:
	// a clock-based stall (from a time read before the engine started, or
	// from the first arrival) slid into the end of the "calm" window when
	// start-up or sends ran late, which pushed its p99 to about a second.
	// The 5-request margin absorbs reordering between concurrent senders.
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if i := n.Add(1) - 1; i >= 105 && i < 200 {
			time.Sleep(600 * time.Millisecond)
		}
	}))
	defer srv.Close()
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 3, RequestsPerSecond: 100, MaxInFlight: 200, TimeoutSeconds: 5})
	if len(fr.Intervals) != 3 {
		t.Fatalf("intervals %+v", fr.Intervals)
	}
	calm, stall := fr.Intervals[0], fr.Intervals[1]
	// Requests due during the stall take at least 600 ms. The calm window
	// must be far faster; compare relatively so a loaded CI box (slow calm
	// tail) does not fail the test while a missing stall still does.
	if stall.P50Ms < 300 || calm.P99Ms*3 > stall.P50Ms {
		t.Fatalf("stall window p50 %.1f ms, calm window p99 %.1f ms", stall.P50Ms, calm.P99Ms)
	}
	if stall.InFlight == 0 && fr.Intervals[0].InFlight == 0 {
		t.Fatalf("in-flight gauge never saw the stalled requests: %+v", fr.Intervals)
	}
}

func TestIntervalsDroppedPerWindow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 40, MaxInFlight: 2, TimeoutSeconds: 5})
	req, dropped := sumIntervals(fr.Intervals)
	if dropped != fr.Metrics.DroppedIterations || dropped == 0 {
		t.Fatalf("per-window dropped %d, total %d", dropped, fr.Metrics.DroppedIterations)
	}
	if req != fr.Metrics.TotalRequests {
		t.Fatalf("per-window requests %d, total %d", req, fr.Metrics.TotalRequests)
	}
}

func TestIntervalsLiveAndCancelled(t *testing.T) {
	srv := okServer(t)
	e := NewEngine("l", models.TestConfig{URL: srv.URL, DurationSeconds: 10, RequestsPerSecond: 100, Workers: 5, TimeoutSeconds: 5}, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2600 * time.Millisecond)
	snap := e.MetricsSnapshot()
	if snap.Interval == nil || snap.Interval.Requests != 100 || snap.Interval.T > 2 {
		t.Fatalf("live interval %+v", snap.Interval)
	}
	e.Stop()
	waitDone(t, e, 3*time.Second)
	fr := e.FinalResult()
	if n := len(fr.Intervals); n != 3 {
		t.Fatalf("cancelled after 2.6 s: %d intervals, want 3 (the last one partial)", n)
	}
	last := fr.Intervals[2]
	if last.T < 2.5 || last.T > 2.8 || last.Requests < 50 || last.Requests > 80 {
		t.Fatalf("partial window %+v", last)
	}
	req, _ := sumIntervals(fr.Intervals)
	if req != fr.Metrics.TotalRequests {
		t.Fatalf("per-window requests %d, total %d", req, fr.Metrics.TotalRequests)
	}
}
