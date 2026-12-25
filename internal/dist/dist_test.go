package dist

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func testLimits(allowPrivate bool) models.Limits {
	l := models.DefaultLimits()
	l.AllowPrivate = allowPrivate
	return l
}

func target(t *testing.T) (*httptest.Server, *atomic.Int64) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// pipeAgent starts an in-process agent on one end of a net.Pipe.
func pipeAgent(t *testing.T, name string, opts AgentOptions) Endpoint {
	ctrl, agent := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = Serve(ctx, agent, opts); agent.Close() }()
	t.Cleanup(func() { cancel(); agent.Close(); <-done })
	return Endpoint{Name: name, RW: ctrl}
}

func baseConfig(url string) models.TestConfig {
	return models.TestConfig{URL: url, Method: "GET", DurationSeconds: 2, Workers: 4, TimeoutSeconds: 5}
}

func TestSplitConfig(t *testing.T) {
	cfg := models.TestConfig{RequestsPerSecond: 1001, Workers: 10, MaxInFlight: 7}
	parts, err := SplitConfig(cfg, 3)
	if err != nil {
		t.Fatal(err)
	}
	var rate, workers, mif int
	for _, p := range parts {
		rate += p.RequestsPerSecond
		workers += p.Workers
		mif += p.MaxInFlight
	}
	if rate != 1001 || workers != 10 || mif != 7 || parts[0].RequestsPerSecond != 334 || parts[2].RequestsPerSecond != 333 {
		t.Fatalf("split: %+v", parts)
	}
	if _, err := SplitConfig(models.TestConfig{RequestsPerSecond: 2}, 3); err == nil {
		t.Fatal("rate below agent count should fail")
	}
}

func TestTwoPipeAgentsMergeToTheSum(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	var progressCalls atomic.Int64
	res, err := Run(context.Background(), "t1", baseConfig(srv.URL), eps, Options{OnProgress: func(Progress, int) { progressCalls.Add(1) }})
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, a := range res.Agents {
		if a.Status != models.StatusCompleted || a.Requests == 0 {
			t.Fatalf("agent %+v", a)
		}
		if a.Share.Workers != 2 {
			t.Fatalf("share workers %d, want 2", a.Share.Workers)
		}
		// A closed-loop share has no target rate: the report carries the
		// rate the agent measured.
		if a.RPS <= 0 || a.RPS > float64(a.Requests) {
			t.Fatalf("agent %s measured rate %v for %d requests", a.Label, a.RPS, a.Requests)
		}
		sum += a.Requests
	}
	fr := res.Final
	if fr.Metrics.TotalRequests != sum || fr.Latency.Count != sum || fr.StatusCodes[200] != sum {
		t.Fatalf("merged %d requests (latency count %d, 200s %d), agents sum %d", fr.Metrics.TotalRequests, fr.Latency.Count, fr.StatusCodes[200], sum)
	}
	if res.Partial || fr.Test.Error != "" || fr.Test.Status != models.StatusCompleted || fr.Test.Config.Workers != 4 {
		t.Fatalf("unexpected status %q error %q workers %d", fr.Test.Status, fr.Test.Error, fr.Test.Config.Workers)
	}
	if len(fr.Intervals) == 0 || fr.DurationSec < 1.9 || fr.Throughput <= 0 {
		t.Fatalf("intervals %d duration %v throughput %v", len(fr.Intervals), fr.DurationSec, fr.Throughput)
	}
	if progressCalls.Load() == 0 {
		t.Fatal("no progress callbacks")
	}
}

func TestConstantRateSplitsTheRate(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true)}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := baseConfig(srv.URL)
	cfg.RequestsPerSecond, cfg.MaxInFlight = 200, 50 // executor left empty: defaults like the engine
	res, err := Run(context.Background(), "t2", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	// Every one of the 400 slots (200/s for 2 s) is either sent or counted as
	// dropped, however busy the machine is: a starved agent drops the tail
	// of its schedule instead of sending fewer requests silently.
	if got := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; got != 400 || fr.Metrics.TotalRequests == 0 {
		t.Fatalf("sent %d + dropped %d = %d, want 400 slots (200/s for 2 s)", fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations, got)
	}
	if fr.Metrics.DroppedIterations > 0 {
		t.Logf("busy machine: %d of 400 slots dropped", fr.Metrics.DroppedIterations)
	}
	if fr.TargetRPS != 200 || fr.ServiceTime == nil || fr.Omission == nil || !fr.Omission.Corrected {
		t.Fatalf("target %v service %v omission %+v", fr.TargetRPS, fr.ServiceTime, fr.Omission)
	}
	for _, a := range res.Agents {
		if a.Share.RequestsPerSecond != 100 || a.Requests <= 0 || a.Requests > 200 {
			t.Fatalf("agent %+v", a)
		}
	}
}

func TestFailedAgentGivesLabelledPartialResult(t *testing.T) {
	srv, _ := target(t)
	good := pipeAgent(t, "good", AgentOptions{Limits: testLimits(true)})
	// Wrong token: fails the handshake.
	bad := pipeAgent(t, "bad", AgentOptions{Limits: testLimits(true), Token: "right"})
	// Agent that refuses private targets: fails at run time.
	strict := pipeAgent(t, "strict", AgentOptions{Limits: testLimits(false)})
	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 1
	res, err := Run(context.Background(), "t3", cfg, []Endpoint{good, bad, strict}, Options{Token: "wrong"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Partial || !strings.Contains(res.Final.Test.Error, "partial result: 1 of 3 agents") {
		t.Fatalf("partial %v error %q", res.Partial, res.Final.Test.Error)
	}
	if !strings.Contains(res.Agents[1].Error, "authentication failed") {
		t.Fatalf("bad agent error %q", res.Agents[1].Error)
	}
	if !strings.Contains(res.Agents[2].Error, "--allow-private") {
		t.Fatalf("strict agent error %q", res.Agents[2].Error)
	}
	if res.Final.Metrics.TotalRequests != res.Agents[0].Requests {
		t.Fatalf("merged %d, good agent %d", res.Final.Metrics.TotalRequests, res.Agents[0].Requests)
	}
	if strings.Contains(res.Final.Test.Error, "good") || strings.Contains(res.Final.Test.Error, "strict") {
		t.Fatalf("endpoint names leaked into the report: %q", res.Final.Test.Error)
	}
	// The report itself carries the partial flag and one entry per agent.
	if !res.Final.Partial || res.Final.Environment == nil || len(res.Final.Environment.Agents) != 3 {
		t.Fatalf("partial %v environment %+v", res.Final.Partial, res.Final.Environment)
	}
	ag := res.Final.Environment.Agents
	if ag[0].Label != "agent 1" || ag[0].Status != models.StatusCompleted || ag[0].Requests != res.Agents[0].Requests || ag[0].OS == "" || ag[0].CPUs == 0 {
		t.Errorf("agent 1 = %+v", ag[0])
	}
	if ag[1].Status != models.StatusFailed || !strings.Contains(ag[1].Error, "authentication failed") {
		t.Errorf("agent 2 = %+v", ag[1])
	}
	b, _ := json.Marshal(res.Final)
	if strings.Contains(string(b), "good") || strings.Contains(string(b), "strict") {
		t.Fatalf("endpoint names leaked into the JSON report")
	}
}

func TestCancelStopsAgentsAndStillMerges(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true)}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 30
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := Run(ctx, "t4", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("stop took %s", time.Since(start))
	}
	if res.Final.Test.Status != models.StatusCancelled || res.Final.Metrics.TotalRequests == 0 {
		t.Fatalf("status %q total %d", res.Final.Test.Status, res.Final.Metrics.TotalRequests)
	}
}

func TestTCPAgentNeedsTokenAndLoopback(t *testing.T) {
	srv, _ := target(t)
	if err := ListenAndServe(context.Background(), ListenOptions{Addr: "127.0.0.1:18301"}); err == nil {
		t.Fatal("listening without a token should fail")
	}
	err := ListenAndServe(context.Background(), ListenOptions{Addr: "0.0.0.0:18302", AgentOptions: AgentOptions{Token: "x"}})
	if err != ErrPublicListen {
		t.Fatalf("public listen: %v", err)
	}
	cert, err := NewAgentCert()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- ListenAndServe(ctx, ListenOptions{Addr: "127.0.0.1:18300", Cert: &cert, AgentOptions: AgentOptions{Token: "s3cret", Limits: testLimits(true)}, Ready: func(a net.Addr) { ready <- a }})
	}()
	defer func() { cancel(); <-done }()
	addr := (<-ready).String()
	pin := DialOptions{Pins: []string{CertFingerprint(cert)}}

	specs, err := ParseAgents(addr)
	if err != nil {
		t.Fatal(err)
	}
	ep, err := Connect(context.Background(), specs[0], "", nil, pin)
	if err != nil {
		t.Fatal(err)
	}
	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 1
	res, err := Run(context.Background(), "t5", cfg, []Endpoint{ep}, Options{Token: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Final.Metrics.TotalRequests == 0 || res.Agents[0].RTTMs < 0 || res.Agents[0].Version != "" {
		t.Fatalf("tcp run: total %d rtt %v", res.Final.Metrics.TotalRequests, res.Agents[0].RTTMs)
	}
	// The listener serves the next controller too; a wrong token is refused.
	ep2, err := DialTCP(context.Background(), addr, pin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), "t6", cfg, []Endpoint{ep2}, Options{Token: "nope"}); err == nil || !strings.Contains(res2err(err), "no agent") {
		t.Fatalf("wrong token: %v", err)
	}
}

func res2err(err error) string { return err.Error() }

func TestParseAgents(t *testing.T) {
	s, err := ParseAgents("ssh://me@box1:2222, box2:9000,ssh://box3")
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 3 || !s[0].SSH || s[0].User != "me" || s[0].Port != "2222" || s[1].Addr != "box2:9000" || s[2].Host != "box3" {
		t.Fatalf("%+v", s)
	}
	for _, bad := range []string{"", "box", "ssh://"} {
		if _, err := ParseAgents(bad); err == nil {
			t.Fatalf("%q should fail", bad)
		}
	}
}

func TestClockSkewWarning(t *testing.T) {
	srv, _ := target(t)
	agentNow = func() int64 { return nowNs() + int64(300*time.Millisecond) }
	defer func() { agentNow = nowNs }()
	ep := pipeAgent(t, "skewed", AgentOptions{Limits: testLimits(true)})
	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 1
	res, err := Run(context.Background(), "t7", cfg, []Endpoint{ep}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	off := res.Agents[0].OffsetMs
	if off < 250 || off > 350 {
		t.Fatalf("offset %v ms, want about 300", off)
	}
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "clock is") {
		t.Fatalf("warnings %q", res.Warnings)
	}
}

func TestUnreachableAgentMakesResultPartial(t *testing.T) {
	srv, _ := target(t)
	good := pipeAgent(t, "good", AgentOptions{Limits: testLimits(true)})
	_, err := DialTCP(context.Background(), "127.0.0.1:18319", DialOptions{Insecure: true}) // nothing listens here
	if err == nil {
		t.Skip("something listens on 18319")
	}
	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 1
	res, err := Run(context.Background(), "t8", cfg, []Endpoint{good, UnreachableEndpoint("down", err)}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Partial || !strings.Contains(res.Final.Test.Error, "1 of 2 agents") || res.Agents[0].Share.Workers != 4 {
		t.Fatalf("partial %v error %q share %+v", res.Partial, res.Final.Test.Error, res.Agents[0].Share)
	}
}

// TestSplitConfigSplitsDialPacing: agents share the target's accept queue, so
// a set total is split like the rate and every agent receives its share in
// the config; unset stays unset (each agent's platform default).
func TestSplitConfigSplitsDialPacing(t *testing.T) {
	cases := []struct {
		in   int
		want []int
	}{
		{0, []int{0, 0}},
		{101, []int{51, 50}},
		{1, []int{1, 1}},
		{-1, []int{-1, -1}},
	}
	for _, c := range cases {
		parts, err := SplitConfig(models.TestConfig{Workers: 2, MaxDialsPerSec: c.in}, 2)
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range parts {
			if p.MaxDialsPerSec != c.want[i] {
				t.Errorf("maxDialsPerSec %d: agent %d got %d, want %d", c.in, i, p.MaxDialsPerSec, c.want[i])
			}
		}
	}
}

// An agent never reads a file named by the controller's config.
func TestAgentRefusesProtosetPath(t *testing.T) {
	a := pipeAgent(t, "a", AgentOptions{Limits: testLimits(true)})
	cfg := models.TestConfig{Protocol: models.ProtocolGRPC, URL: "127.0.0.1:1", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 1,
		GRPC: &models.GRPCConfig{Method: "a.B/C", Plaintext: true, Protoset: "/etc/passwd"}}
	_, err := Run(context.Background(), "t-protoset", cfg, []Endpoint{a}, Options{})
	if err == nil || !strings.Contains(err.Error(), "agent refused the config: grpc.protoset") {
		t.Fatalf("agent ran a config with a protoset path: %v", err)
	}
}
