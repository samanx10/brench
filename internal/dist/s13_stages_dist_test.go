package dist

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// -n with rate stages on two agents: like one machine, the shared schedule
// ends after n slots. 2s:500 ramps 0 -> 500 (125 then 375 per second), so
// the first 300 are 125 + 175 and the window ends at slot 300 (~1.55 s).
func TestDistRequestsWithRateStages(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 3, RequestsPerSecond: 500, Executor: models.ExecutorConstantRate,
		MaxInFlight: 100, TimeoutSeconds: 5, Stages: []models.Stage{{DurationSeconds: 2, Rate: 500}, {DurationSeconds: 1, Rate: 0}}}
	res, err := Run(context.Background(), "sn", cfg, eps, Options{MaxRequests: 300})
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	if sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; sent != 300 {
		t.Fatalf("sent + dropped = %d, want 300", sent)
	}
	var got []int64
	for _, iv := range fr.Intervals {
		got = append(got, iv.Requests+iv.Dropped)
	}
	if !slices.Equal(got, []int64{125, 175}) {
		t.Fatalf("merged windows %v, want 125/175", got)
	}
	for i, a := range res.Agents {
		if !strings.HasSuffix(a.Schedule, "; the schedule ends after 300 requests in all") || a.Requests == 0 {
			t.Fatalf("agent %d: %+v", i, a)
		}
	}
}

// --max-rate on worker stages across agents: each agent caps its workers
// at its part of the cap, so the total holds.
func TestDistWorkerStagesRateCap(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 2, Workers: 4, RequestsPerSecond: 40, Executor: models.ExecutorClosed, TimeoutSeconds: 5,
		Stages: []models.Stage{{DurationSeconds: 1, Workers: 4}, {DurationSeconds: 1, Workers: 4}}}
	parts, err := SplitConfig(cfg, 2)
	if err != nil || parts[0].RequestsPerSecond != 20 || parts[1].RequestsPerSecond != 20 || parts[0].Workers != 4 {
		t.Fatalf("split %+v %v", parts, err)
	}
	res, err := Run(context.Background(), "sc", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n := res.Final.Metrics.TotalRequests; n < 40 || n > 84 {
		t.Fatalf("%d requests in 2 s capped at 40/s", n)
	}
	for i, a := range res.Agents {
		if !strings.Contains(a.Schedule, "capped at 20 of 40 req/s") {
			t.Fatalf("agent %d: %+v", i, a)
		}
	}
	// An agent without the capability is refused with a clear message.
	old := capsAgent(t, CapProto, CapStages, CapConn, CapSeedCount, CapData)
	res, err = Run(context.Background(), "sc-old", cfg, []Endpoint{old}, Options{})
	if err == nil || res == nil || !strings.Contains(res.Agents[0].Error, "cannot cap worker stages with --max-rate") {
		t.Fatalf("old agent: %v %+v", err, res)
	}
}

// -n with worker stages across agents splits the count like workers.
func TestDistRequestsWithWorkerStages(t *testing.T) {
	srv, hits := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 3, Workers: 4, Executor: models.ExecutorClosed, TimeoutSeconds: 5,
		Stages: []models.Stage{{DurationSeconds: 1, Workers: 4}, {DurationSeconds: 2, Workers: 4}}}
	res, err := Run(context.Background(), "sw-n", cfg, eps, Options{MaxRequests: 31})
	if err != nil {
		t.Fatal(err)
	}
	if res.Final.Metrics.TotalRequests != 31 || hits.Load() != 31 {
		t.Fatalf("%d requests (server %d), want 31", res.Final.Metrics.TotalRequests, hits.Load())
	}
	if !strings.HasSuffix(res.Agents[0].Schedule, "; ends after 16 of the run's 31 requests") || res.Agents[0].Requests != 16 || res.Agents[1].Requests != 15 {
		t.Fatalf("agents %+v", res.Agents)
	}
}

// Agents report their own CPU (environment.clientCpuPct in the partial):
// the merged result keeps it per agent, never as the controller's.
func TestDistAgentsReportCPU(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	res, err := Run(context.Background(), "cpu", baseConfig(srv.URL), eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Final.Environment.ClientCPUPct != 0 {
		t.Fatalf("merged env has the controller's CPU %v", res.Final.Environment.ClientCPUPct)
	}
	for i, a := range res.Agents {
		env := res.Final.Environment.Agents[i]
		if a.CPUPct <= 0 || a.CPUPct > 100 || env.ClientCPUPct != a.CPUPct {
			t.Fatalf("agent %d: report %v, env %+v", i, a.CPUPct, env)
		}
	}
}

// capsAgent is a Sprint 12 agent: it says hello with caps and answers
// pings, nothing else.
func capsAgent(t *testing.T, caps ...string) Endpoint {
	ctrl, agent := net.Pipe()
	go func() {
		defer agent.Close()
		_ = json.NewEncoder(agent).Encode(Message{V: ProtocolVersion, Type: MsgHello, Agent: "0.12.0", Caps: caps})
		go func() { _ = json.NewEncoder(agent).Encode(Message{V: ProtocolVersion, Type: MsgReady}) }()
		sc := bufio.NewScanner(agent)
		for sc.Scan() {
			var m Message
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				return
			}
			if m.Type == MsgPing {
				_ = json.NewEncoder(agent).Encode(Message{V: ProtocolVersion, Type: MsgPong, Seq: m.Seq, TimeNs: time.Now().UnixNano()})
			}
		}
	}()
	t.Cleanup(func() { ctrl.Close() })
	return Endpoint{Name: "old", RW: ctrl}
}
