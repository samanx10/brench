package dist

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestDistRateStagesMergeToTheSchedule(t *testing.T) {
	// --stages 2s:500,1s:0 on two agents: the merged windows are exactly
	// the single-machine schedule, 125/375/250 sent (or dropped) per second.
	srv, hits := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 3, RequestsPerSecond: 500, Executor: models.ExecutorConstantRate,
		MaxInFlight: 100, TimeoutSeconds: 5, Stages: []models.Stage{{DurationSeconds: 2, Rate: 500}, {DurationSeconds: 1, Rate: 0}}}
	res, err := Run(context.Background(), "st", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	var got []int64
	for _, iv := range fr.Intervals {
		got = append(got, iv.Requests+iv.Dropped)
	}
	if !slices.Equal(got, []int64{125, 375, 250}) {
		t.Fatalf("merged windows %v, want 125/375/250", got)
	}
	if sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; sent != 750 {
		t.Fatalf("sent + dropped = %d, want 750", sent)
	}
	if fr.Metrics.DroppedIterations == 0 && hits.Load() != 750 {
		t.Fatalf("server saw %d requests", hits.Load())
	}
	if fr.TargetRPS != 250 {
		t.Fatalf("target %v, want the scheduled average 250", fr.TargetRPS)
	}
	for i, a := range res.Agents {
		if a.Status != models.StatusCompleted || a.Requests+0 == 0 {
			t.Fatalf("agent %+v", a)
		}
		want := []string{"1/2 of stages 2s:500,1s:0 (slot 1 of every 2)", "1/2 of stages 2s:500,1s:0 (slot 2 of every 2)"}[i]
		if a.Schedule != want {
			t.Fatalf("agent %d schedule %q, want %q", i, a.Schedule, want)
		}
		if env := fr.Environment.Agents[i]; env.Schedule != want || env.Rate != 0 {
			t.Fatalf("environment agent %+v", env)
		}
	}
	if res.Agents[0].Requests+res.Agents[1].Requests != fr.Metrics.TotalRequests {
		t.Fatal("agent requests do not add up")
	}
}

func TestDistWorkerStagesMergeToTheSchedule(t *testing.T) {
	// 0 -> 4 workers over 1 s, hold, 4 -> 0: agent 1 runs workers 1 and 3,
	// agent 2 workers 2 and 4; the merged windows show 2.5/4/2.5 workers.
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 3, Workers: 4, Executor: models.ExecutorClosed, TimeoutSeconds: 5,
		Stages: []models.Stage{{DurationSeconds: 1, Workers: 4}, {DurationSeconds: 1, Workers: 4}, {DurationSeconds: 1, Workers: 0}}}
	res, err := Run(context.Background(), "sw", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []float64
	for _, iv := range res.Final.Intervals {
		got = append(got, iv.Workers)
	}
	if !slices.Equal(got, []float64{2.5, 4, 2.5}) {
		t.Fatalf("merged workers per window %v, want 2.5/4/2.5", got)
	}
	for i, a := range res.Agents {
		if a.Workers != 2 || !strings.HasPrefix(a.Schedule, "2 of 4 workers of stages 1s:4w,1s:4w,1s:0w") || a.Requests == 0 {
			t.Fatalf("agent %d: %+v", i, a)
		}
	}
}

func TestDistStagesRefuseAgentWithoutCapability(t *testing.T) {
	cfg := models.TestConfig{URL: "http://127.0.0.1:1/", DurationSeconds: 2, RequestsPerSecond: 10, Executor: models.ExecutorConstantRate, TimeoutSeconds: 1,
		Stages: []models.Stage{{DurationSeconds: 2, Rate: 10}}}
	res, err := Run(context.Background(), "t-old", cfg, []Endpoint{oldAgent(t)}, Options{})
	if err == nil || res == nil || len(res.Agents) != 1 || !strings.Contains(res.Agents[0].Error, "brench 0.9.0, which cannot run its share of --stages") {
		t.Fatalf("old agent: %v %+v", err, res)
	}
}

func TestSplitConfigKeepsStagesWhole(t *testing.T) {
	cfg := models.TestConfig{RequestsPerSecond: 500, MaxInFlight: 9, Executor: models.ExecutorConstantRate,
		Stages: []models.Stage{{DurationSeconds: 2, Rate: 500}, {DurationSeconds: 1, Rate: 0}}}
	parts, err := SplitConfig(cfg, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range parts {
		if p.RequestsPerSecond != 500 || !slices.Equal(p.Stages, cfg.Stages) {
			t.Fatalf("share %+v", p)
		}
	}
	if parts[0].MaxInFlight+parts[1].MaxInFlight != 9 {
		t.Fatal("max in flight must still split")
	}
	w := models.TestConfig{Workers: 1, Executor: models.ExecutorClosed, Stages: []models.Stage{{DurationSeconds: 1, Workers: 1}}}
	if _, err := SplitConfig(w, 2); err == nil || !strings.Contains(err.Error(), "peak at 1 workers") {
		t.Fatalf("1 worker across 2 agents: %v", err)
	}
}
