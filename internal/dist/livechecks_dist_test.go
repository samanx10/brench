package dist

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Agents stream their check counts and data use (CapLiveChecks): the
// controller's live view counts them while the run goes, not only at the
// end, and the last frame agrees with the merged result.
func TestDistLiveChecksAndData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("u") == "bad" {
			w.WriteHeader(500)
		}
	}))
	t.Cleanup(srv.Close)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL + "/?u={{.Data.u}}", Method: "GET", DurationSeconds: 3, Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, Workers: 4, MaxInFlight: 10, TimeoutSeconds: 5,
		Data:  &models.DataSource{Rows: []map[string]string{{"u": "ok"}, {"u": "ok"}, {"u": "ok"}, {"u": "bad"}}, Mode: models.DataSequential, Name: "users.csv"},
		Check: []models.Check{{Status: "200"}}}
	var mu sync.Mutex
	var frames []Live
	var progChecks int64
	res, err := Run(context.Background(), "live-checks", cfg, eps, Options{LiveEvery: 100 * time.Millisecond, OnLive: func(l Live) {
		mu.Lock()
		frames = append(frames, l)
		mu.Unlock()
	}, OnProgress: func(p Progress, _ int) {
		mu.Lock()
		for _, c := range p.Checks {
			progChecks = max(progChecks, c.Passes+c.Fails)
		}
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	midRun := false
	for _, l := range frames {
		if l.ChecksPartial {
			t.Fatalf("partial with agents that stream checks: %+v", l)
		}
		if l.Phase == "measure" && len(l.Checks) == 1 && l.Checks[0].Passes > 0 && l.Checks[0].Fails > 0 && len(l.Data) == 1 && l.Data[0].Used > 0 {
			midRun = true
		}
	}
	if progChecks == 0 {
		t.Error("OnProgress (the plain progress line) never carried check counts")
	}
	if !midRun {
		for _, l := range frames {
			t.Logf("%s req=%d checks=%+v data=%+v", l.Phase, l.Requests, l.Checks, l.Data)
		}
		t.Fatalf("no frame during the run counted checks and data (%d frames)", len(frames))
	}
	last := frames[len(frames)-1]
	fr := res.Final
	if len(fr.Checks) != 1 || len(last.Checks) != 1 || last.Checks[0] != fr.Checks[0] {
		t.Fatalf("last live checks %+v, result %+v", last.Checks, fr.Checks)
	}
	if len(last.Data) != 1 || last.Data[0].Used != fr.Data[0].Used || last.Data[0].Source != "users.csv" {
		t.Fatalf("last live data %+v, result %+v", last.Data, fr.Data)
	}
}

// An agent without CapLiveChecks (an older brench) still runs; its counts
// join the live view with its result, and until then the view says the
// counts are partial.
func TestMergeLiveChecksFromOlderAgents(t *testing.T) {
	cur := &liveState{status: "measure", liveChecks: true,
		checks: []models.CheckStat{{Name: "status 200", Passes: 10, Fails: 1}},
		data:   []models.DataReport{{Source: "users.csv", Mode: models.DataSequential, Rows: 5, Used: 4}}}
	old := &liveState{status: "measure"}
	labels := []string{"agent 1", "agent 2"}
	l := mergeLive([]*liveState{cur, old}, labels, labels, true)
	if !l.ChecksPartial || len(l.Checks) != 1 || l.Checks[0].Passes != 10 || l.Checks[0].Fails != 1 || l.Data[0].Used != 4 {
		t.Fatalf("while the old agent runs: %+v %+v partial=%v", l.Checks, l.Data, l.ChecksPartial)
	}
	old.status = AgentDone
	old.checks = []models.CheckStat{{Name: "status 200", Passes: 5}}
	old.data = []models.DataReport{{Source: "users.csv", Mode: models.DataSequential, Rows: 5, Used: 5, Exhausted: true}}
	l = mergeLive([]*liveState{cur, old}, labels, labels, true)
	if l.ChecksPartial || l.Checks[0].Passes != 15 || l.Data[0].Rows != 10 || l.Data[0].Used != 9 || !l.Data[0].Exhausted {
		t.Fatalf("after its result: %+v %+v partial=%v", l.Checks, l.Data, l.ChecksPartial)
	}
	// a run without checks or data is never partial
	if l := mergeLive([]*liveState{{status: "measure"}}, labels[:1], labels[:1], false); l.ChecksPartial || l.Checks != nil || l.Data != nil {
		t.Fatalf("no checks: %+v", l)
	}
	// progress messages replace the cumulative counts; one without them keeps the last
	s := &liveState{}
	s.apply(&Progress{Phase: "measure", Checks: []models.CheckStat{{Name: "c", Passes: 3}}})
	s.apply(&Progress{Phase: "measure"})
	if len(s.checks) != 1 || s.checks[0].Passes != 3 || s.prog.Checks != nil {
		t.Fatalf("apply: %+v", s)
	}
	if !slices.Contains(agentCaps, CapLiveChecks) {
		t.Fatal("agents do not announce livechecks1")
	}
}
