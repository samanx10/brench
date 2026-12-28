package dist

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// TestDistRampMatchesOneMachine: --rate 100 --ramp 2s on two agents. Each
// agent used to ramp its own 50/s from its own slot 0, so the merged
// schedule was one slot per agent ahead at the start (26/74/100 against
// 25/75/100 on one machine). Agents now run interleaved slots of the one
// ramped schedule.
func TestDistRampMatchesOneMachine(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 3, RequestsPerSecond: 100, RampUpSeconds: 2, MaxInFlight: 50, TimeoutSeconds: 5}
	res, err := Run(context.Background(), "ramp", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	var got []int64
	for _, iv := range fr.Intervals {
		got = append(got, iv.Requests+iv.Dropped)
	}
	if !slices.Equal(got, []int64{25, 75, 100}) {
		t.Fatalf("merged windows %v, want 25/75/100 as on one machine", got)
	}
	if fr.TargetRPS < 66 || fr.TargetRPS > 67.4 || fr.Metrics.TotalRequests+fr.Metrics.DroppedIterations != 200 {
		t.Fatalf("target %.2f, sent %d: want 66.7/s (200 slots over 3 s)", fr.TargetRPS, fr.Metrics.TotalRequests+fr.Metrics.DroppedIterations)
	}
	for i, a := range res.Agents {
		if !strings.Contains(a.Schedule, "every 2nd slot") && !strings.Contains(a.Schedule, "of every 2") {
			t.Errorf("agent %d schedule %q", i, a.Schedule)
		}
	}
}

// An agent without CapRampShare (an older brench) still runs a ramp: the
// controller splits the rate per agent as before.
func TestDistRampOlderAgentSplitsTheRate(t *testing.T) {
	saved := agentCaps
	agentCaps = slices.DeleteFunc(slices.Clone(saved), func(c string) bool { return c == CapRampShare })
	t.Cleanup(func() { agentCaps = saved })
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 3, RequestsPerSecond: 100, RampUpSeconds: 2, MaxInFlight: 50, TimeoutSeconds: 5}
	res, err := Run(context.Background(), "ramp-old", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range res.Agents {
		if a.Schedule != "" || a.Share.RequestsPerSecond != 50 {
			t.Errorf("agent %d: schedule %q rate %d, want its own 50/s", i, a.Schedule, a.Share.RequestsPerSecond)
		}
	}
	if sent := res.Final.Metrics.TotalRequests + res.Final.Metrics.DroppedIterations; sent < 198 || sent > 202 {
		t.Fatalf("sent %d", sent)
	}
}
