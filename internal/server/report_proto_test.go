package server

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func protoResult(cfg models.TestConfig, env string, errs map[string]int64, codes map[int]int64) models.FinalResult {
	return models.FinalResult{
		SchemaVersion: 2,
		Test:          models.Test{ID: "t1", Status: models.StatusCompleted, Config: cfg},
		Metrics:       models.MetricsSnapshot{TotalRequests: 100, SuccessfulRequests: 90, FailedRequests: 10},
		Latency:       models.LatencyStats{Count: 100, P50: 1, P99: 2, Max: 3},
		Throughput:    50, DurationSec: 2,
		Errors: errs, StatusCodes: codes,
		Environment: &models.Environment{Protocol: env},
	}
}

func renderString(t *testing.T, fr models.FinalResult) string {
	t.Helper()
	var b bytes.Buffer
	if err := RenderReport(&b, fr); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestHTMLReportSpeaksTheProtocol(t *testing.T) {
	g := renderString(t, protoResult(models.TestConfig{Protocol: "grpc", URL: "h:1", Workers: 4,
		GRPC: &models.GRPCConfig{Method: "a.B/C", Data: "[redacted: 12 bytes]", Plaintext: true}},
		"grpc unary", map[string]int64{"grpc ResourceExhausted": 10}, nil))
	for _, want := range []string{"gRPC unary", "calls/s", "gRPC status", "ResourceExhausted", "Rate limited", "12 bytes (text not stored)", "Metadata sent", "Every call, over time"} {
		if !strings.Contains(g, want) {
			t.Errorf("grpc report lacks %q", want)
		}
	}
	for _, bad := range []string{"Where the time went", "<h2>Status codes</h2>", "Network errors", "req/s"} {
		if strings.Contains(g, bad) {
			t.Errorf("grpc report shows HTTP-only %q", bad)
		}
	}
	sub := renderString(t, protoResult(models.TestConfig{Protocol: "websocket", URL: "ws://h/x", Workers: 2,
		WebSocket: &models.WebSocketConfig{Mode: "subscribe"}}, "websocket subscribe", nil, nil))
	for _, want := range []string{"p99 gap", "msg/s", "What this subscribe run measures", "Gap, ms", "Outcomes"} {
		if !strings.Contains(sub, want) {
			t.Errorf("subscribe report lacks %q", want)
		}
	}
	conn := renderString(t, protoResult(models.TestConfig{Protocol: "websocket", URL: "ws://h/x", WebSocket: &models.WebSocketConfig{Mode: "connect"}},
		"websocket connect", nil, map[int]int64{101: 100}))
	if !strings.Contains(conn, "HTTP status on the upgrade") || !strings.Contains(conn, "Switching Protocols") || !strings.Contains(conn, "handshakes/s") {
		t.Errorf("connect report lacks the upgrade status table")
	}
	h := renderString(t, protoResult(models.TestConfig{URL: "http://h/", Method: "GET"}, "", nil, map[int]int64{200: 100}))
	if !strings.Contains(h, "<h2>Status codes</h2>") || !strings.Contains(h, "req/s") {
		t.Errorf("HTTP report changed")
	}
}

func TestHTMLReportShowsGRPCStreams(t *testing.T) {
	fr := protoResult(models.TestConfig{Protocol: "grpc", URL: "h:1", Workers: 4,
		GRPC: &models.GRPCConfig{Method: "a.B/Stream", Plaintext: true}}, "grpc server-streaming", nil, nil)
	fr.Stream = &models.StreamStats{Kind: models.GRPCServerStream, Streams: 60, Messages: 600, MessagesPerSecond: 200,
		FirstMessage: &models.LatencyStats{Count: 60, P50: 28.1, P90: 30, P99: 31, Max: 40},
		Gap:          &models.LatencyStats{Count: 540, P50: 6.7, P90: 7, P99: 9, Max: 12}}
	h := renderString(t, fr)
	for _, want := range []string{"<h2>Streams</h2>", "Time to first message", "Gap between messages", "200.0 msg/s", "Messages received", "540", "gRPC server-streaming", "gRPC h:1 a.B/Stream"} {
		if !strings.Contains(h, want) {
			t.Errorf("stream report lacks %q", want)
		}
	}
	if strings.Contains(h, "Half-close to reply") {
		t.Error("server streaming shows a client-streaming row")
	}
	if strings.Contains(h, "gRPC unary") || strings.Contains(h, "Messages (") {
		t.Error("stream report names the wrong kind or a doubled label")
	}
	fr.Stream = &models.StreamStats{Kind: models.GRPCClientStream, Streams: 10, Messages: 50, AfterClose: &models.LatencyStats{Count: 10, P50: 20}}
	if h := renderString(t, fr); !strings.Contains(h, "Half-close to reply") || !strings.Contains(h, "Messages sent") {
		t.Error("client streaming row missing")
	}
	fr.Stream = nil
	if h := renderString(t, fr); strings.Contains(h, "<h2>Streams</h2>") {
		t.Error("unary report shows a Streams panel")
	}
}

func TestHTMLScatterColoursProtoFailures(t *testing.T) {
	yes, no := true, false
	fr := protoResult(models.TestConfig{Protocol: "grpc", URL: "h:1", Workers: 4, GRPC: &models.GRPCConfig{Method: "a.B/C"}},
		"grpc unary", map[string]int64{"grpc Unavailable": 1}, nil)
	fr.Samples = []models.Sample{{T: 0.1, LatencyMs: 1, Status: -1, OK: &yes}, {T: 0.2, LatencyMs: 2, Status: -1, OK: &no, Error: "grpc Unavailable"}}
	out := renderString(t, fr)
	for _, want := range []string{"stroke:var(--ok)", "stroke:var(--c5xx)", "succeeded</span>", ">failed</span>", "Failed calls are drawn in red"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	if strings.Contains(out, "do not record") || strings.Contains(out, "stroke:var(--net)") {
		t.Error("samples with outcomes must not be called outcome-less or drawn as network errors")
	}
	// Samples saved before outcomes existed: one colour, and the note says why.
	fr.Samples = []models.Sample{{T: 0.1, LatencyMs: 1, Status: -1}, {T: 0.2, LatencyMs: 2, Status: -1}}
	out = renderString(t, fr)
	if !strings.Contains(out, "stroke:var(--ok)") || strings.Contains(out, "stroke:var(--c5xx)") || !strings.Contains(out, "do not record") {
		t.Error("old proto samples should be drawn as one colour with the outcome note")
	}
}

// The omission block of a WebSocket or gRPC report speaks the protocol's words,
// including the engine's verdict sentence.
func TestHTMLReportOmissionSpeaksTheProtocol(t *testing.T) {
	fr := protoResult(models.TestConfig{Protocol: "grpc", URL: "h:1", Executor: models.ExecutorConstantRate, RequestsPerSecond: 50,
		GRPC: &models.GRPCConfig{Method: "a.B/C", Plaintext: true}}, "grpc unary", nil, nil)
	fr.Omission = &models.OmissionReport{Executor: models.ExecutorConstantRate, Corrected: true, ServiceP99Ms: 2, CorrectedP99Ms: 9, HiddenP99Ms: 7,
		MaxQueueDelayMs: 20, LateStartsPct: 12,
		Verdict: "p99 from the intended send time is 9 ms against 2 ms of service time: requests queued behind slow ones."}
	h := renderString(t, fr)
	for _, want := range []string{"send to reply", "Measured from when each call was due", "calls queued behind slow ones"} {
		if !strings.Contains(h, want) {
			t.Errorf("grpc omission block lacks %q", want)
		}
	}
	for _, bad := range []string{"send to response", "each request was due", "requests queued"} {
		if strings.Contains(h, bad) {
			t.Errorf("grpc omission block says %q", bad)
		}
	}
	fr.Test.Config = models.TestConfig{URL: "http://h/", Method: "GET", Executor: models.ExecutorConstantRate, RequestsPerSecond: 50}
	fr.Environment = nil
	if h := renderString(t, fr); !strings.Contains(h, "send to response") || !strings.Contains(h, "each request was due") {
		t.Error("HTTP omission block changed")
	}
}
