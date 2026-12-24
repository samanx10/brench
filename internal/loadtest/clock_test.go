package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
)

// TestSubMillisecondLatency runs against a server that holds every request
// for 200 µs (busy-waiting: time.Sleep cannot sleep that short on Windows)
// and checks that the measured service time is in a sensible band. With a
// coarse clock (Windows' runtime clock moves in 0.3-1 ms steps) p50 came out
// as 0 or as a whole step.
func TestSubMillisecondLatency(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	if os.Getenv("BRENCH_SKIP_CLOCK_RESOLUTION") != "" {
		t.Skip("BRENCH_SKIP_CLOCK_RESOLUTION set")
	}
	if in := clock.Describe(); in.Reason == "forced by BRENCH_CLOCK=runtime" {
		t.Skip("runtime clock forced: the server hold itself would be coarse")
	}
	const hold = 200 * time.Microsecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t0 := clock.Now()
		for clock.Since(t0) < hold {
		}
		w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)

	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5})
	if fr.Metrics.TotalRequests < 100 {
		t.Fatalf("only %d requests", fr.Metrics.TotalRequests)
	}
	lat := fr.Latency
	t.Logf("clock %s; %d requests; min %.3f p50 %.3f p90 %.3f p99 %.3f ms; ttfb p50 %.3f ms",
		clock.Describe().Source, fr.Metrics.TotalRequests, lat.Min, lat.P50, lat.P90, lat.P99, ttfbP50(fr))
	// The request cannot take less than the hold; loopback, net/http and a
	// busy CI box add some hundreds of µs at most at the median.
	if lat.P50 < 0.2 || lat.P50 > 2 {
		t.Fatalf("p50 %.3f ms, want 0.2-2 ms for a 200 µs server hold", lat.P50)
	}
	if lat.Min < 0.2 {
		t.Fatalf("min %.3f ms is below the 200 µs hold: the clock is too coarse", lat.Min)
	}
	if p := ttfbP50(fr); p < 0.2 || p > 2 {
		t.Fatalf("ttfb p50 %.3f ms, want 0.2-2 ms", p)
	}
}

func ttfbP50(fr models.FinalResult) float64 {
	if fr.Phases == nil {
		return -1
	}
	return fr.Phases.TTFB.P50
}

// TestSleepUntilNeverEarly: a constant-rate slot must not be sent before it
// is due on the measurement clock, even though timers run on the (possibly
// coarser) runtime clock.
func TestSleepUntilNeverEarly(t *testing.T) {
	ctx := context.Background()
	for i := 0; i < 200; i++ {
		due := clock.Now().Add(time.Duration(50+i*7) * time.Microsecond)
		if !sleepUntil(ctx, due) {
			t.Fatal("sleepUntil returned false without cancellation")
		}
		if early := clock.Until(due); early > 0 {
			t.Fatalf("woke %v before the due time (iteration %d)", early, i)
		}
	}
}

// BenchmarkRequestTiming is the clock work one keep-alive request does in a
// sender: loop check, send and completion times, two trace marks and the
// phase result. Compare BRENCH_CLOCK=runtime with the default on Windows.
func BenchmarkRequestTiming(b *testing.B) {
	tr := newTracer()
	end := clock.Now().Add(time.Hour)
	var p phaseTimes
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !clock.Now().Before(end) {
			b.Fatal("past end")
		}
		tr.reset()
		start := clock.Now()
		tr.mark(&tr.wrote)
		tr.mark(&tr.firstByte)
		done := clock.Now()
		tr.result(done, &p)
		_ = done.Sub(start)
	}
}
