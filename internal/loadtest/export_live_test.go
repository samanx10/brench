package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// TestLiveViewShowsBacklogAndServiceTime: a target that takes 50 ms with only
// 2 senders at 200 req/s can serve 40 req/s, so due slots pile up. The live
// view must show that backlog while running, the service time next to the
// corrected latency, and fall back to the final result once done.
func TestLiveViewShowsBacklogAndServiceTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
	}))
	defer srv.Close()
	e := NewEngine("live", models.TestConfig{URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 200, MaxInFlight: 2, TimeoutSeconds: 5}, testLimits())
	if v := e.Live(); v.Done || v.Backlog != 0 {
		t.Fatalf("before start: %+v", v)
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1300 * time.Millisecond)
	v := e.Live()
	if v.Done || v.TargetRPS != 200 {
		t.Fatalf("running view: done %v target %v", v.Done, v.TargetRPS)
	}
	if v.Backlog < 100 {
		t.Errorf("backlog %d, want > 100 (about 200 due, about 50 sent)", v.Backlog)
	}
	if v.Service.Count == 0 || v.Service.P99 >= v.Snapshot.P99LatencyMs {
		t.Errorf("service p99 %v must be below corrected p99 %v", v.Service.P99, v.Snapshot.P99LatencyMs)
	}
	// Intervals are not checked here: a window is published only once no
	// backlogged slot can still land in it, so with this backlog it lags.
	if len(v.Histogram) == 0 {
		t.Error("no histogram while running")
	}
	waitDone(t, e, 10*time.Second)
	f := e.Live()
	fr := e.FinalResult()
	if !f.Done || f.Backlog != 0 || f.Snapshot.TotalRequests != fr.Metrics.TotalRequests || len(f.Intervals) != len(fr.Intervals) || len(f.Intervals) == 0 {
		t.Errorf("final view %+v does not match the final result", f.Snapshot)
	}
}

func TestLiveViewClosedLoopHasNoBacklog(t *testing.T) {
	srv := okServer(t)
	e := NewEngine("live-closed", models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5}, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	v := e.Live()
	if v.Backlog != 0 || v.TargetRPS != 0 || v.Service.Count == 0 {
		t.Errorf("closed view: backlog %d target %v service %+v", v.Backlog, v.TargetRPS, v.Service)
	}
	waitDone(t, e, 10*time.Second)
}
