package dist

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestLiveMergesAgentHistograms(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 100 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := baseConfig(srv.URL)
	cfg.RequestsPerSecond, cfg.MaxInFlight, cfg.Executor = 200, 20, models.ExecutorConstantRate
	var mu sync.Mutex
	var frames []Live
	res, err := Run(context.Background(), "live", cfg, eps, Options{LiveEvery: 50 * time.Millisecond, OnLive: func(l Live) {
		mu.Lock()
		frames = append(frames, l)
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(frames) < 5 {
		t.Fatalf("%d live frames", len(frames))
	}
	if frames[0].Phase != "connecting" {
		t.Errorf("first frame phase %q, want connecting", frames[0].Phase)
	}
	var sawMeasure bool
	var lastCount int64
	for _, f := range frames {
		if f.Phase == "measure" {
			sawMeasure = true
		}
		if f.Latency.Count < lastCount {
			t.Fatalf("merged latency count went down: %d -> %d", lastCount, f.Latency.Count)
		}
		lastCount = f.Latency.Count
	}
	if !sawMeasure {
		t.Error("no measure frame")
	}
	last := frames[len(frames)-1]
	if last.Phase != "done" || len(last.Agents) != 2 {
		t.Fatalf("last frame phase %q agents %d", last.Phase, len(last.Agents))
	}
	var sumReq int64
	for _, a := range last.Agents {
		if a.Status != AgentDone || a.Requests == 0 || a.Target != 100 || a.P99Ms <= 0 {
			t.Fatalf("agent row %+v", a)
		}
		sumReq += a.Requests
	}
	// The live histogram is the sum of what agents streamed: an exact merge,
	// and the agents' last progress carries their final numbers, so the last
	// frame agrees with the report.
	if last.Latency.Count != sumReq || last.Service.Count != sumReq || last.Requests != sumReq {
		t.Fatalf("live latency %d service %d requests %d, agent rows sum %d", last.Latency.Count, last.Service.Count, last.Requests, sumReq)
	}
	if last.Latency.Count != res.Final.Latency.Count || last.Latency.P99 != res.Final.Latency.P99 || last.Service.P99 != res.Final.ServiceTime.P99 {
		t.Fatalf("live count %d p99 %v service p99 %v, final %d %v %v", last.Latency.Count, last.Latency.P99, last.Service.P99, res.Final.Latency.Count, res.Final.Latency.P99, res.Final.ServiceTime.P99)
	}
	if last.TargetRPS != 200 || len(last.Histogram) == 0 || len(last.Intervals) == 0 {
		t.Fatalf("target %v hist %d intervals %d", last.TargetRPS, len(last.Histogram), len(last.Intervals))
	}
	// Two agents at 100/s each: the first merged second holds both agents'
	// requests, so more than one agent's worth is impossible to reach alone
	// on a quiet box; a starved one (seen: 68 sent per agent in 2 s) sends
	// fewer, never more than the schedule.
	if iv := last.Intervals[0]; iv.Requests <= 0 || iv.Requests > 250 {
		t.Fatalf("first merged window %d requests, want 1..250 (both agents, 100/s each)", iv.Requests)
	} else if iv.Requests < 150 {
		t.Logf("busy machine: first merged window %d requests (about 200 when idle)", iv.Requests)
	}
}
