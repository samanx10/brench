package dist

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestDistRequestsAtARateInterleave(t *testing.T) {
	// -n 250 --rate 100 on two agents: like one machine, 250 requests in
	// 2.5 s, windows 100/100/50, each agent half of the slots.
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	// No executor: a rate alone means constant-rate (as the CLI sends it).
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 3, RequestsPerSecond: 100, MaxInFlight: 50, TimeoutSeconds: 5}
	res, err := Run(context.Background(), "rn", cfg, eps, Options{MaxRequests: 250})
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	if sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; sent != 250 {
		t.Fatalf("sent + dropped = %d, want 250", sent)
	}
	var got []int64
	for _, iv := range fr.Intervals {
		got = append(got, iv.Requests+iv.Dropped)
	}
	if !slices.Equal(got, []int64{100, 100, 50}) {
		t.Fatalf("merged windows %v, want 100/100/50", got)
	}
	if fr.TargetRPS != 100 {
		t.Fatalf("target %v, want 100", fr.TargetRPS)
	}
	if fr.Test.Config.Requests != 250 {
		t.Fatalf("config requests %d, want the run's -n 250", fr.Test.Config.Requests)
	}
	for i, a := range res.Agents {
		want := []string{"125 of 250 requests at 100/s (slot 1 of every 2)", "125 of 250 requests at 100/s (slot 2 of every 2)"}[i]
		if a.Schedule != want || a.Requests != 125 {
			t.Fatalf("agent %d: %+v", i, a)
		}
	}
}

func TestDistClosedRequestsAndSeed(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Query().Get("v"))
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	run := func(seed uint64) []string {
		mu.Lock()
		seen = nil
		mu.Unlock()
		opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
		eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
		cfg := models.TestConfig{URL: srv.URL + "/?v={{randInt 0 1000000000}}", Method: "GET", DurationSeconds: 10, Workers: 2,
			Executor: models.ExecutorClosed, TimeoutSeconds: 5}
		res, err := Run(context.Background(), "sn", cfg, eps, Options{MaxRequests: 41, Seed: &seed})
		if err != nil {
			t.Fatal(err)
		}
		if n := res.Final.Metrics.TotalRequests; n != 41 {
			t.Fatalf("-n 41 on 2 agents: %d requests", n)
		}
		if res.Agents[0].Requests != 21 || res.Agents[1].Requests != 20 {
			t.Fatalf("agents ran %d and %d, want 21 and 20", res.Agents[0].Requests, res.Agents[1].Requests)
		}
		if e := res.Final.Environment; e == nil || e.Seed == nil || *e.Seed != seed {
			t.Fatalf("environment.seed %+v, want %d", e, seed)
		}
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(seen)
		slices.Sort(out)
		return out
	}
	a, b, c := run(42), run(42), run(43)
	if !slices.Equal(a, b) {
		t.Fatalf("same seed, different values:\n%v\n%v", a, b)
	}
	if slices.Equal(a, c) {
		t.Fatal("another seed drew the same values")
	}
	// Agents are seeded apart: no value repeats across the 41 requests.
	if u := slices.Compact(slices.Clone(a)); len(u) != len(a) {
		t.Fatalf("repeated values across agents: %s", strings.Join(a, ","))
	}
}
