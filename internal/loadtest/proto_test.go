package loadtest

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/prototarget"
)

func wsServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(prototarget.WSHandler(time.Now()))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func grpcServer(t *testing.T) string {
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

func ws(mode, msg string) *models.WebSocketConfig {
	return &models.WebSocketConfig{Mode: mode, Message: msg}
}

// within fails unless lo <= v <= hi.
func within(t *testing.T, what string, v, lo, hi float64) {
	t.Helper()
	if v < lo || v > hi {
		t.Fatalf("%s = %.3f, want between %.1f and %.1f", what, v, lo, hi)
	}
}

func TestWSEchoRecoversServerDelay(t *testing.T) {
	u := wsServer(t) + "/ws/echo?delay_ms=20"
	fr := runEngine(t, models.TestConfig{URL: u, Protocol: models.ProtocolWebSocket, WebSocket: ws("", "ping"),
		DurationSeconds: 2, RequestsPerSecond: 100, MaxInFlight: 20, TimeoutSeconds: 5})
	if fr.Metrics.FailedRequests != 0 || len(fr.Errors) != 0 {
		t.Fatalf("errors: %v", fr.Errors)
	}
	if n := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; n != 200 {
		t.Fatalf("sent + dropped = %d, want 200 slots", n)
	}
	// Server delay 20 ms: no round trip can be faster, and the median is 20 ms
	// plus loopback. The upper bounds are loose so a starved machine (the full
	// suite runs packages in parallel) does not fail them; corrected latency
	// includes service time, so it is never below it.
	within(t, "service p50", fr.ServiceTime.P50, 19.5, 100)
	within(t, "corrected p50", fr.Latency.P50, fr.ServiceTime.P50-0.5, 150)
	if len(fr.StatusCodes) != 0 {
		t.Fatalf("websocket messages have no HTTP status, got %v", fr.StatusCodes)
	}
	if fr.Environment.Protocol != "websocket echo" || fr.Phases != nil {
		t.Fatalf("environment %q, phases %v", fr.Environment.Protocol, fr.Phases)
	}
	within(t, "throughput", fr.Throughput, 50, 101) // sent + dropped = slots is the exact check
}

// TestWSEchoCountsQueueing: the server holds replies for 300 ms of every
// second and only 2 connections are open, so arrivals during a stall wait.
// Corrected latency must show it; service time mostly cannot.
func TestWSEchoCountsQueueing(t *testing.T) {
	u := wsServer(t) + "/ws/echo?every=1&for=300"
	fr := runEngine(t, models.TestConfig{URL: u, Protocol: models.ProtocolWebSocket, WebSocket: ws(models.WSModeEcho, "x"),
		DurationSeconds: 3, RequestsPerSecond: 400, MaxInFlight: 2, TimeoutSeconds: 5})
	if fr.Latency.P99 < 200 {
		t.Fatalf("corrected p99 %.1f ms: the 300 ms stalls were not counted", fr.Latency.P99)
	}
	if fr.ServiceTime.P90 > 50 {
		t.Fatalf("service p90 %.1f ms: only the requests in flight at a stall should be slow", fr.ServiceTime.P90)
	}
	if fr.Omission == nil || fr.Omission.HiddenP99Ms < 100 {
		t.Fatalf("omission report does not show the hidden queueing: %+v", fr.Omission)
	}
	t.Logf("corrected p99 %.1f ms, service p99 %.1f ms, dropped %d", fr.Latency.P99, fr.ServiceTime.P99, fr.Metrics.DroppedIterations)
}

func TestWSConnectMode(t *testing.T) {
	u := wsServer(t) + "/ws/echo"
	fr := runEngine(t, models.TestConfig{URL: u, Protocol: models.ProtocolWebSocket, WebSocket: ws(models.WSModeConnect, ""),
		DurationSeconds: 2, RequestsPerSecond: 50, MaxInFlight: 10, TimeoutSeconds: 5, MaxDialsPerSec: -1})
	if fr.Metrics.FailedRequests != 0 || fr.StatusCodes[101] != fr.Metrics.TotalRequests || fr.Metrics.TotalRequests < 95 {
		t.Fatalf("connect: total %d, codes %v, errors %v", fr.Metrics.TotalRequests, fr.StatusCodes, fr.Errors)
	}
}

func TestWSSubscribeCountsMessages(t *testing.T) {
	u := wsServer(t) + "/ws/subscribe?rate=200"
	fr := runEngine(t, models.TestConfig{URL: u, Protocol: models.ProtocolWebSocket, WebSocket: ws(models.WSModeSubscribe, ""),
		DurationSeconds: 2, Workers: 2, TimeoutSeconds: 5})
	// 2 connections x 200 msg/s.
	within(t, "messages/s", fr.Throughput, 360, 404)
	// Gaps of 5 ms on a fixed server schedule. A starved machine delivers
	// late messages in bursts (tiny gaps, then a long one), so check the mean
	// gap, which only depends on how many messages arrived, and that the
	// median is not above the schedule.
	within(t, "mean gap", fr.Latency.Avg, 4, 6.5)
	within(t, "gap p50", fr.Latency.P50, 0, 7)
	if fr.Metrics.FailedRequests != 0 {
		t.Fatalf("errors: %v", fr.Errors)
	}
	if len(fr.Intervals) != 2 {
		t.Fatalf("intervals: %d", len(fr.Intervals))
	}
}

func TestWSExpectMismatchIsAnError(t *testing.T) {
	u := wsServer(t) + "/ws/echo"
	cfg := ws("", "hello")
	cfg.Expect = "nope"
	fr := runEngine(t, models.TestConfig{URL: u, Protocol: models.ProtocolWebSocket, WebSocket: cfg,
		DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5})
	if fr.Metrics.TotalRequests == 0 || fr.Errors[errUnexpected] != fr.Metrics.TotalRequests {
		t.Fatalf("total %d, errors %v", fr.Metrics.TotalRequests, fr.Errors)
	}
}

func TestWSUpgradeRefusedKeepsStatus(t *testing.T) {
	u := wsServer(t) + "/nope"
	fr := runEngine(t, models.TestConfig{URL: u, Protocol: models.ProtocolWebSocket, WebSocket: ws("", "x"),
		DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5})
	if fr.StatusCodes[404] == 0 || fr.Errors["websocket upgrade refused"] == 0 {
		t.Fatalf("codes %v errors %v", fr.StatusCodes, fr.Errors)
	}
}

func TestProtocolValidation(t *testing.T) {
	strict := models.DefaultLimits()
	cases := []struct {
		name string
		cfg  models.TestConfig
		want string
	}{
		{"ws private", models.TestConfig{URL: "ws://127.0.0.1:1/x", Protocol: "websocket", WebSocket: ws("", "x")}, "private"},
		{"ws scheme", models.TestConfig{URL: "http://example.com/", Protocol: "websocket", WebSocket: ws("", "x")}, "ws://"},
		{"ws no message", models.TestConfig{URL: "ws://example.com/", Protocol: "websocket"}, "message"},
		{"ws mode", models.TestConfig{URL: "ws://example.com/", Protocol: "websocket", WebSocket: ws("bogus", "x")}, "mode"},
		{"ws big", models.TestConfig{URL: "ws://example.com/", Protocol: "websocket", WebSocket: ws("", strings.Repeat("a", 2<<20))}, "limit"},
		{"grpc private", models.TestConfig{URL: "127.0.0.1:50051", Protocol: "grpc", GRPC: &models.GRPCConfig{Method: "a.B/C"}}, "private"},
		{"grpc localhost", models.TestConfig{URL: "localhost:50051", Protocol: "grpc", GRPC: &models.GRPCConfig{Method: "a.B/C"}}, "private"},
		{"grpc method", models.TestConfig{URL: "example.com:443", Protocol: "grpc", GRPC: &models.GRPCConfig{Method: "nothing"}}, "package.Service/Method"},
		{"grpc scheme", models.TestConfig{URL: "https://example.com:443", Protocol: "grpc", GRPC: &models.GRPCConfig{Method: "a.B/C"}}, "host:port"},
		{"grpc data", models.TestConfig{URL: "example.com:443", Protocol: "grpc", GRPC: &models.GRPCConfig{Method: "a.B/C", Data: strings.Repeat("a", 2<<20)}}, "limit"},
		{"proto", models.TestConfig{URL: "example.com:443", Protocol: "smtp"}, "unknown protocol"},
	}
	for _, c := range cases {
		c.cfg.DurationSeconds, c.cfg.Workers, c.cfg.TimeoutSeconds = 1, 1, 5
		err := ValidateConfig(c.cfg, strict)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want it to mention %q", c.name, err, c.want)
		}
	}
}

// The dialer guard is what stops a public name that resolves to a private
// address: validation only looked the name up once.
func TestProtoDialerBlocksPrivate(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	dial := protoDialer(models.DefaultLimits(), -1)
	if _, err := dial(context.Background(), "tcp", ln.Addr().String()); !errors.Is(err, errPrivateAddress) {
		t.Fatalf("dial to loopback: %v, want errPrivateAddress", err)
	}
}

func grpcCfg(addr, data string) models.TestConfig {
	return models.TestConfig{URL: addr, Protocol: models.ProtocolGRPC,
		GRPC: &models.GRPCConfig{Method: prototarget.GRPCMethod, Data: data, Plaintext: true}, TimeoutSeconds: 5}
}

func TestGRPCRecoversServerDelay(t *testing.T) {
	cfg := grpcCfg(grpcServer(t), `{"message":"hi","delayMs":20}`)
	cfg.DurationSeconds, cfg.RequestsPerSecond, cfg.MaxInFlight = 2, 100, 20
	fr := runEngine(t, cfg)
	if fr.Metrics.FailedRequests != 0 {
		t.Fatalf("errors: %v", fr.Errors)
	}
	if n := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; n != 200 {
		t.Fatalf("sent + dropped = %d, want 200", n)
	}
	// No call can beat the 20 ms delay; upper bounds stay loose for a starved
	// machine (-race, parallel packages), where slots may also be dropped:
	// sent + dropped = slots above is the exact check.
	within(t, "service p50", fr.ServiceTime.P50, 19.5, 100)
	within(t, "throughput", fr.Throughput, 50, 101)
	if fr.Environment.Protocol != "grpc unary" || len(fr.StatusCodes) != 0 {
		t.Fatalf("env %q codes %v", fr.Environment.Protocol, fr.StatusCodes)
	}
}

func TestGRPCClosedAndStatusClasses(t *testing.T) {
	cfg := grpcCfg(grpcServer(t), `{"code":14}`)
	cfg.DurationSeconds, cfg.Workers = 1, 4
	fr := runEngine(t, cfg)
	if fr.Metrics.TotalRequests == 0 || fr.Errors["grpc Unavailable"] != fr.Metrics.TotalRequests {
		t.Fatalf("total %d errors %v", fr.Metrics.TotalRequests, fr.Errors)
	}
	cfg = grpcCfg(grpcServer(t), `{"delayMs":2000}`)
	cfg.DurationSeconds, cfg.Workers, cfg.TimeoutSeconds = 2, 2, 1
	fr = runEngine(t, cfg)
	if fr.Errors["grpc DeadlineExceeded"] == 0 {
		t.Fatalf("timeouts: %v", fr.Errors)
	}
}

func TestGRPCCountsQueueing(t *testing.T) {
	cfg := grpcCfg(grpcServer(t), `{"stallEveryS":1,"stallForMs":300}`)
	cfg.DurationSeconds, cfg.RequestsPerSecond, cfg.MaxInFlight = 3, 400, 2
	fr := runEngine(t, cfg)
	if fr.Latency.P99 < 200 || fr.ServiceTime.P90 > 50 {
		t.Fatalf("corrected p99 %.1f, service p90 %.1f: queueing not separated", fr.Latency.P99, fr.ServiceTime.P90)
	}
	t.Logf("corrected p99 %.1f ms, service p99 %.1f ms", fr.Latency.P99, fr.ServiceTime.P99)
}

func TestGRPCSetupErrors(t *testing.T) {
	addr := grpcServer(t)
	for data, want := range map[string]string{`{"nope":1}`: "does not match"} {
		cfg := grpcCfg(addr, data)
		cfg.DurationSeconds, cfg.Workers = 1, 1
		e := NewEngine("t", cfg, testLimits())
		if err := e.Start(context.Background()); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("data %s: %v", data, err)
		}
	}
	cfg := grpcCfg(addr, "")
	cfg.GRPC.Method = "brench.target.Target/Missing"
	cfg.DurationSeconds, cfg.Workers = 1, 1
	if err := NewEngine("t", cfg, testLimits()).Start(context.Background()); err == nil || !strings.Contains(err.Error(), "no method") {
		t.Fatalf("missing method: %v", err)
	}
}

func TestGRPCProtoset(t *testing.T) {
	b, err := proto.Marshal(&descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{prototarget.GRPCFile()}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "target.protoset")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := grpcCfg(grpcServer(t), `{"message":"x"}`)
	cfg.GRPC.Protoset = path
	cfg.DurationSeconds, cfg.Workers = 1, 2
	fr := runEngine(t, cfg)
	if fr.Metrics.TotalRequests == 0 || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("total %d errors %v", fr.Metrics.TotalRequests, fr.Errors)
	}
}

// WebSocket and gRPC samples have no HTTP status, so they carry their
// outcome (ok, and the error category of a failure); HTTP samples do not.
func TestProtoSamplesCarryOutcome(t *testing.T) {
	addr := grpcServer(t)
	check := func(name string, fr models.FinalResult, wantOK bool, wantErr string) {
		t.Helper()
		if len(fr.Samples) == 0 {
			t.Fatalf("%s: no samples", name)
		}
		for _, s := range fr.Samples {
			if s.OK == nil || *s.OK != wantOK || s.Error != wantErr {
				t.Fatalf("%s: sample %+v ok %v, want ok %v error %q", name, s, s.OK, wantOK, wantErr)
			}
		}
	}
	cfg := grpcCfg(addr, `{"code":14}`)
	cfg.DurationSeconds, cfg.Workers = 1, 2
	check("grpc failing", runEngine(t, cfg), false, "grpc Unavailable")
	cfg = grpcCfg(addr, `{"message":"x"}`)
	cfg.DurationSeconds, cfg.Workers = 1, 2
	check("grpc ok", runEngine(t, cfg), true, "")

	u := wsServer(t) + "/ws/echo"
	wc := ws("", "hello")
	wc.Expect = "nope"
	check("ws mismatch", runEngine(t, models.TestConfig{URL: u, Protocol: models.ProtocolWebSocket, WebSocket: wc,
		DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5}), false, errUnexpected)
	check("ws connect", runEngine(t, models.TestConfig{URL: u, Protocol: models.ProtocolWebSocket, WebSocket: ws(models.WSModeConnect, ""),
		DurationSeconds: 1, RequestsPerSecond: 20, MaxInFlight: 4, TimeoutSeconds: 5, MaxDialsPerSec: -1}), true, "")

	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer h.Close()
	fr := runEngine(t, models.TestConfig{URL: h.URL, Method: "GET", DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5})
	for _, s := range fr.Samples {
		if s.OK != nil || s.Error != "" || s.Status != 503 {
			t.Fatalf("http sample %+v must keep only its status", s)
		}
	}
}
