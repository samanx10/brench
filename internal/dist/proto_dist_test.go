package dist

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/prototarget"
)

func grpcTarget(t *testing.T) string {
	t.Helper()
	s, err := prototarget.NewGRPCServer(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(s.Stop)
	return ln.Addr().String()
}

func twoAgents(t *testing.T) []Endpoint {
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	return []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
}

func TestDistGRPCServerStreamMergesStreams(t *testing.T) {
	cfg := models.TestConfig{Protocol: models.ProtocolGRPC, URL: grpcTarget(t), DurationSeconds: 2, Workers: 4, TimeoutSeconds: 5,
		RequestsPerSecond: 40,
		GRPC:              &models.GRPCConfig{Method: prototarget.GRPCStreamMethod, Plaintext: true, Connections: 4, Data: `{"count":3,"intervalMs":5}`}}
	res, err := Run(context.Background(), "t-grpc", cfg, twoAgents(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, a := range res.Agents {
		if a.Status != models.StatusCompleted || a.Share.GRPC.Connections != 2 || a.Share.RequestsPerSecond != 20 {
			t.Fatalf("agent %+v share %+v", a, a.Share.GRPC)
		}
		sum += a.Requests
	}
	fr := res.Final
	if fr.Metrics.FailedRequests != 0 || fr.Metrics.TotalRequests != sum {
		t.Fatalf("merged %d requests, agents %d, errors %v", fr.Metrics.TotalRequests, sum, fr.Errors)
	}
	if n := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; n != 80 {
		t.Fatalf("sent + dropped = %d, want 80 slots over both agents", n)
	}
	st := fr.Stream
	if st == nil || st.Kind != models.GRPCServerStream || st.Streams != sum || st.Messages != 3*sum || st.Gap.Count != 2*sum {
		t.Fatalf("merged stream %+v for %d calls", st, sum)
	}
	if fr.Environment.Protocol != "grpc server-streaming" {
		t.Fatalf("protocol %q", fr.Environment.Protocol)
	}
}

func TestDistWSSubscribeMergesGaps(t *testing.T) {
	srv := httptest.NewServer(prototarget.WSHandler(time.Now()))
	t.Cleanup(srv.Close)
	u := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/subscribe?rate=100"
	cfg := models.TestConfig{Protocol: models.ProtocolWebSocket, URL: u, DurationSeconds: 2, Workers: 2, TimeoutSeconds: 5,
		WebSocket: &models.WebSocketConfig{Mode: models.WSModeSubscribe}}
	res, err := Run(context.Background(), "t-ws", cfg, twoAgents(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, a := range res.Agents {
		sum += a.Requests
	}
	fr := res.Final
	if fr.Metrics.TotalRequests != sum || fr.Latency.Count != sum || sum < 200 {
		t.Fatalf("merged %d gaps (latency count %d), agents %d", fr.Metrics.TotalRequests, fr.Latency.Count, sum)
	}
	// Gaps of 10 ms on the server's fixed schedule. The server catches up
	// after a stall, so on a loaded machine late messages arrive in bursts
	// (tiny gaps, then a long one) and the median can drop far below 10 ms
	// (0.02 ms was seen with four agents busy). The mean gap depends only on
	// how many messages arrived, so bracket that, and keep the median from
	// exceeding the bracket's top.
	if fr.Latency.Avg < 5 || fr.Latency.Avg > 40 {
		t.Fatalf("mean gap %.2f ms, want about 10 ms at 100 msg/s", fr.Latency.Avg)
	}
	if fr.Latency.P50 > 40 {
		t.Fatalf("gap p50 %.2f ms, above the 10 ms schedule", fr.Latency.P50)
	}
	if fr.Environment.Protocol != "websocket subscribe" {
		t.Fatalf("protocol %q", fr.Environment.Protocol)
	}
}

// oldAgent speaks protocol v2 but announces no capabilities, like a brench
// from before WebSocket and gRPC agents.
func oldAgent(t *testing.T) Endpoint {
	ctrl, agent := net.Pipe()
	go func() {
		defer agent.Close()
		_ = json.NewEncoder(agent).Encode(Message{V: ProtocolVersion, Type: MsgHello, Agent: "0.9.0"})
		// ready right after hello (no token); written from this goroutine so
		// it can never overtake hello on the pipe
		go func() { _ = json.NewEncoder(agent).Encode(Message{V: ProtocolVersion, Type: MsgReady}) }()
		sc := bufio.NewScanner(agent)
		for sc.Scan() {
			var m Message
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				return
			}
			switch m.Type {
			case MsgPing:
				_ = json.NewEncoder(agent).Encode(Message{V: ProtocolVersion, Type: MsgPong, Seq: m.Seq, TimeNs: time.Now().UnixNano()})
			}
		}
	}()
	t.Cleanup(func() { ctrl.Close() })
	return Endpoint{Name: "old", RW: ctrl}
}

func TestDistProtoRefusesAgentWithoutCapability(t *testing.T) {
	cfg := models.TestConfig{Protocol: models.ProtocolGRPC, URL: "127.0.0.1:1", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 1,
		GRPC: &models.GRPCConfig{Method: "a.B/C", Plaintext: true}}
	res, err := Run(context.Background(), "t-old", cfg, []Endpoint{oldAgent(t)}, Options{})
	if err == nil || res == nil || len(res.Agents) != 1 || !strings.Contains(res.Agents[0].Error, "brench 0.9.0, which cannot run distributed grpc benchmarks") {
		t.Fatalf("old agent: %v %+v", err, res)
	}
}

func TestDistBidiStreamRateMergesAsFixedRate(t *testing.T) {
	cfg := models.TestConfig{Protocol: models.ProtocolGRPC, URL: grpcTarget(t), DurationSeconds: 2, Workers: 4, TimeoutSeconds: 5,
		GRPC: &models.GRPCConfig{Method: prototarget.GRPCChatMethod, Plaintext: true, StreamRate: 10}}
	res, err := Run(context.Background(), "t-bidi", cfg, twoAgents(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	c := fr.Test.Config
	if c.Executor != models.ExecutorConstantRate || c.RequestsPerSecond != 40 || c.MaxInFlight != 4 || fr.ServiceTime == nil {
		t.Fatalf("merged config %s rate %d in flight %d service %v", c.Executor, c.RequestsPerSecond, c.MaxInFlight, fr.ServiceTime)
	}
	if n := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; n != 80 {
		t.Fatalf("sent + dropped = %d, want 80", n)
	}
	if fr.Stream == nil || fr.Stream.Messages != fr.Metrics.SuccessfulRequests {
		t.Fatalf("stream %+v", fr.Stream)
	}
	// The agent table and the report's agents show the schedule each agent
	// ran (10/s x 2 streams), not the closed-loop share that was sent.
	for _, a := range res.Agents {
		if a.Share.Executor != models.ExecutorConstantRate || a.Share.RequestsPerSecond != 20 || a.Share.MaxInFlight != 2 {
			t.Errorf("%s share %s rate %d in flight %d", a.Label, a.Share.Executor, a.Share.RequestsPerSecond, a.Share.MaxInFlight)
		}
	}
	for _, a := range fr.Environment.Agents {
		if a.Rate != 20 || a.Workers != 2 {
			t.Errorf("report agent %s rate %d workers %d", a.Label, a.Rate, a.Workers)
		}
	}
}

func TestResolveShareKeepsHTTPShares(t *testing.T) {
	share := models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 50, MaxInFlight: 5}
	resolveShare(&share, &loadtest.Partial{Executor: models.ExecutorConstantRate, Rate: 50, MaxInFlight: 5})
	if share.RequestsPerSecond != 50 || share.MaxInFlight != 5 {
		t.Fatalf("share %+v", share)
	}
	closed := models.TestConfig{Workers: 3}
	resolveShare(&closed, &loadtest.Partial{})
	resolveShare(&closed, nil)
	if closed.Executor != "" || closed.RequestsPerSecond != 0 {
		t.Fatalf("closed share changed: %+v", closed)
	}
}

// The controller's live view adds the agents' stream counters like the
// final report does, so `--agents` streaming runs show live stream rows.
func TestDistLiveMergesStreams(t *testing.T) {
	cfg := models.TestConfig{Protocol: models.ProtocolGRPC, URL: grpcTarget(t), DurationSeconds: 2, Workers: 4, TimeoutSeconds: 5,
		RequestsPerSecond: 40,
		GRPC:              &models.GRPCConfig{Method: prototarget.GRPCStreamMethod, Plaintext: true, Connections: 4, Data: `{"count":3,"intervalMs":5}`}}
	var last Live
	var midRun bool
	res, err := Run(context.Background(), "t-live-stream", cfg, twoAgents(t), Options{LiveEvery: 50 * time.Millisecond, OnLive: func(l Live) {
		last = l
		if l.Stream != nil && l.Phase != "done" && l.Stream.Messages > 0 {
			midRun = true
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !midRun {
		t.Fatal("no live stream counters while the run was going")
	}
	st, fin := last.Stream, res.Final.Stream
	if st == nil || fin == nil {
		t.Fatalf("live stream %+v, final %+v", st, fin)
	}
	// The last live view is built from each agent's last progress, sent
	// after its engine finished: it must equal the merged final totals.
	if st.Kind != models.GRPCServerStream || st.Streams != fin.Streams || st.Messages != fin.Messages {
		t.Fatalf("live %+v, final %+v", st, fin)
	}
	if st.Gap == nil || fin.Gap == nil || st.Gap.Count != fin.Gap.Count || st.FirstMessage == nil || st.FirstMessage.Count != fin.Streams {
		t.Fatalf("live gap %+v first %+v, final gap %+v", st.Gap, st.FirstMessage, fin.Gap)
	}
	if st.MessagesPerSecond <= 0 {
		t.Fatalf("live msg/s %v", st.MessagesPerSecond)
	}
}

// Progress.Stream is additive within protocol v2: a progress line from an
// older agent (no stream field) still parses and leaves no stream rows, and
// a newer field an older controller does not know is ignored by its decoder.
func TestProgressStreamIsOptional(t *testing.T) {
	var m Message
	if err := json.Unmarshal([]byte(`{"v":2,"type":"progress","snapshot":{"elapsed":1,"requests":5,"failed":0,"rps":5,"inFlight":1}}`), &m); err != nil {
		t.Fatal(err)
	}
	s := &liveState{}
	s.apply(m.Snapshot)
	if l := mergeLive([]*liveState{s}, []string{"a"}, []string{"a"}, false); l.Stream != nil {
		t.Fatalf("old agent progress made stream rows: %+v", l.Stream)
	}
	// A newer agent's stream block, then a progress without one: the last
	// totals stay (a row never vanishes mid-run).
	var h loadtest.Histogram
	h.Record(2 * time.Millisecond)
	enc := h.Encode()
	s.apply(&Progress{Elapsed: 2, Stream: &loadtest.PartialStream{Kind: models.GRPCServerStream, Streams: 4, Messages: 12, First: enc, Gap: enc, AfterClose: (&loadtest.Histogram{}).Encode()}})
	s.apply(&Progress{Elapsed: 3})
	l := mergeLive([]*liveState{s, {}}, []string{"a", "b"}, []string{"a", "b"}, false)
	if l.Stream == nil || l.Stream.Streams != 4 || l.Stream.Messages != 12 || l.Stream.MessagesPerSecond != 4 {
		t.Fatalf("stream %+v", l.Stream)
	}
	type oldProgress struct {
		Requests int64 `json:"requests"`
	}
	b, _ := json.Marshal(Progress{Requests: 3, Stream: &loadtest.PartialStream{Kind: "x"}})
	var op oldProgress
	if err := json.Unmarshal(b, &op); err != nil || op.Requests != 3 {
		t.Fatalf("old decoder: %v %+v", err, op)
	}
}
