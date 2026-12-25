package loadtest

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/prototarget"
)

func grpcServerWith(t *testing.T, o prototarget.ServerOptions) string {
	t.Helper()
	s, err := prototarget.NewGRPCServerWith(time.Now(), o)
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

func streamCfg(addr, method, data string) models.TestConfig {
	cfg := grpcCfg(addr, data)
	cfg.GRPC.Method = method
	return cfg
}

func TestGRPCServerStreamRecoversTiming(t *testing.T) {
	// 20 ms to the first message, then 4 more 10 ms apart: a stream takes
	// at least 60 ms.
	cfg := streamCfg(grpcServer(t), prototarget.GRPCStreamMethod, `{"message":"m","count":5,"delayMs":20,"intervalMs":10}`)
	cfg.DurationSeconds, cfg.RequestsPerSecond, cfg.MaxInFlight = 2, 50, 20
	fr := runEngine(t, cfg)
	if fr.Metrics.FailedRequests != 0 {
		t.Fatalf("errors: %v", fr.Errors)
	}
	if n := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; n != 100 {
		t.Fatalf("sent + dropped = %d, want 100 slots", n)
	}
	st := fr.Stream
	if st == nil || st.Kind != models.GRPCServerStream || fr.Environment.Protocol != "grpc server-streaming" {
		t.Fatalf("stream %+v env %q", st, fr.Environment.Protocol)
	}
	if st.Streams != fr.Metrics.SuccessfulRequests || st.Messages != 5*st.Streams {
		t.Fatalf("streams %d messages %d, want %d streams of 5", st.Streams, st.Messages, fr.Metrics.SuccessfulRequests)
	}
	within(t, "first message p50", st.FirstMessage.P50, 19.5, 120)
	within(t, "gap p50", st.Gap.P50, 9.5, 80)
	if st.Gap.Count != 4*st.Streams {
		t.Fatalf("gap count %d, want 4 per stream (%d)", st.Gap.Count, 4*st.Streams)
	}
	within(t, "stream duration (service) p50", fr.ServiceTime.P50, 59.5, 300)
	within(t, "messages/s", st.MessagesPerSecond, 100, 260)
	t.Logf("first p50 %.1f ms, gap p50 %.1f ms, stream p50 %.1f ms, %.0f msg/s", st.FirstMessage.P50, st.Gap.P50, fr.ServiceTime.P50, st.MessagesPerSecond)
}

func TestGRPCServerStreamStopsAfterN(t *testing.T) {
	cfg := streamCfg(grpcServer(t), prototarget.GRPCStreamMethod, `{"count":1000,"intervalMs":5}`)
	cfg.GRPC.StreamMessages = 3
	cfg.DurationSeconds, cfg.Workers = 1, 2
	fr := runEngine(t, cfg)
	if fr.Metrics.FailedRequests != 0 || fr.Stream.Messages != 3*fr.Stream.Streams || fr.Stream.Streams == 0 {
		t.Fatalf("errors %v, stream %+v", fr.Errors, fr.Stream)
	}
	within(t, "service p50", fr.Latency.P50, 9.5, 200) // 2 gaps of 5 ms, not 1000
}

func TestGRPCClientStream(t *testing.T) {
	// 5 messages paced at 100/s (40 ms of sending), then 20 ms after close.
	cfg := streamCfg(grpcServer(t), prototarget.GRPCCollectMethod, `{"delayMs":20}`)
	cfg.GRPC.StreamMessages, cfg.GRPC.StreamRate = 5, 100
	cfg.DurationSeconds, cfg.RequestsPerSecond, cfg.MaxInFlight = 2, 20, 10
	fr := runEngine(t, cfg)
	if fr.Metrics.FailedRequests != 0 {
		t.Fatalf("errors: %v", fr.Errors)
	}
	if n := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; n != 40 {
		t.Fatalf("sent + dropped = %d, want 40", n)
	}
	st := fr.Stream
	if st.Kind != models.GRPCClientStream || st.Messages != 5*st.Streams || st.AfterClose == nil {
		t.Fatalf("stream %+v", st)
	}
	within(t, "after close p50", st.AfterClose.P50, 19.5, 120)
	within(t, "call p50", fr.ServiceTime.P50, 59.5, 300)
}

func TestGRPCBidiRoundTrip(t *testing.T) {
	cfg := streamCfg(grpcServer(t), prototarget.GRPCChatMethod, `{"message":"p","delayMs":10}`)
	cfg.DurationSeconds, cfg.RequestsPerSecond, cfg.MaxInFlight = 2, 100, 10
	fr := runEngine(t, cfg)
	if fr.Metrics.FailedRequests != 0 {
		t.Fatalf("errors: %v", fr.Errors)
	}
	if n := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; n != 200 {
		t.Fatalf("sent + dropped = %d, want 200", n)
	}
	within(t, "round trip p50", fr.ServiceTime.P50, 9.5, 100)
	st := fr.Stream
	if st.Kind != models.GRPCBidi || st.Messages != fr.Metrics.SuccessfulRequests || st.Streams < 1 || st.Streams > 10 {
		t.Fatalf("stream %+v (ok %d)", st, fr.Metrics.SuccessfulRequests)
	}
}

func TestGRPCBidiStreamRateCountsStalls(t *testing.T) {
	// Replies are held 300 ms of every second. With --stream-rate the
	// round trips are scheduled, so the held ones and the ones queued behind
	// them count from their intended send.
	cfg := streamCfg(grpcServer(t), prototarget.GRPCChatMethod, `{"stallEveryS":1,"stallForMs":300}`)
	cfg.GRPC.StreamRate = 100
	cfg.DurationSeconds, cfg.Workers = 3, 2
	e := NewEngine("t", cfg, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 15*time.Second)
	fr := e.FinalResult()
	if fr.Test.Config.RequestsPerSecond != 200 || fr.Test.Config.Executor != models.ExecutorConstantRate {
		t.Fatalf("config as run: rate %d executor %s", fr.Test.Config.RequestsPerSecond, fr.Test.Config.Executor)
	}
	if n := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; n != 600 {
		t.Fatalf("sent + dropped = %d, want 600", n)
	}
	if fr.Latency.P99 < 200 || fr.ServiceTime.P90 > 50 {
		t.Fatalf("corrected p99 %.1f, service p90 %.1f: queueing not separated", fr.Latency.P99, fr.ServiceTime.P90)
	}
	t.Logf("corrected p99 %.1f ms, service p99 %.1f ms", fr.Latency.P99, fr.ServiceTime.P99)
}

func TestGRPCBidiReopensAfterN(t *testing.T) {
	cfg := streamCfg(grpcServer(t), prototarget.GRPCChatMethod, `{}`)
	cfg.GRPC.StreamMessages = 5
	cfg.DurationSeconds, cfg.Workers = 1, 1
	fr := runEngine(t, cfg)
	st := fr.Stream
	if fr.Metrics.FailedRequests != 0 || st.Messages < 10 {
		t.Fatalf("errors %v stream %+v", fr.Errors, st)
	}
	// One stream per 5 round trips (the last one may be partly used).
	if want := (st.Messages + 4) / 5; st.Streams < want-1 || st.Streams > want+1 {
		t.Fatalf("%d streams for %d messages, want about %d", st.Streams, st.Messages, want)
	}
}

func TestGRPCStreamErrorsAndOptions(t *testing.T) {
	addr := grpcServer(t)
	cfg := streamCfg(addr, prototarget.GRPCStreamMethod, `{"code":8,"count":3}`)
	cfg.DurationSeconds, cfg.Workers = 1, 2
	fr := runEngine(t, cfg)
	if fr.Metrics.TotalRequests == 0 || fr.Errors["grpc ResourceExhausted"] != fr.Metrics.TotalRequests {
		t.Fatalf("errors %v", fr.Errors)
	}
	cfg = streamCfg(addr, prototarget.GRPCChatMethod, `{"delayMs":3000}`)
	cfg.DurationSeconds, cfg.Workers, cfg.TimeoutSeconds = 2, 1, 1
	if fr = runEngine(t, cfg); fr.Errors["grpc DeadlineExceeded"] == 0 {
		t.Fatalf("bidi timeouts: %v", fr.Errors)
	}
	for method, g := range map[string]models.GRPCConfig{
		prototarget.GRPCMethod:       {StreamMessages: 3},
		prototarget.GRPCStreamMethod: {StreamRate: 10},
	} {
		cfg := streamCfg(addr, method, "")
		cfg.GRPC.StreamMessages, cfg.GRPC.StreamRate = g.StreamMessages, g.StreamRate
		cfg.DurationSeconds, cfg.Workers = 1, 1
		if err := NewEngine("t", cfg, testLimits()).Start(context.Background()); err == nil || !strings.Contains(err.Error(), "--stream-") {
			t.Fatalf("%s %+v: %v", method, g, err)
		}
	}
	cfg = streamCfg(addr, prototarget.GRPCChatMethod, "")
	cfg.GRPC.StreamRate = 10
	cfg.DurationSeconds, cfg.RequestsPerSecond = 1, 10
	if err := NewEngine("t", cfg, testLimits()).Start(context.Background()); err == nil || !strings.Contains(err.Error(), "drop --rate") {
		t.Fatalf("stream-rate with rate: %v", err)
	}
}

func TestGRPCReflectionV1AlphaFallback(t *testing.T) {
	cfg := grpcCfg(grpcServerWith(t, prototarget.ServerOptions{NoReflectionV1: true}), `{"message":"x"}`)
	cfg.DurationSeconds, cfg.Workers = 1, 2
	fr := runEngine(t, cfg)
	if fr.Metrics.TotalRequests == 0 || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("v1alpha only: total %d errors %v", fr.Metrics.TotalRequests, fr.Errors)
	}
	cfg = grpcCfg(grpcServerWith(t, prototarget.ServerOptions{NoReflectionV1: true, NoReflectionV1Alpha: true}), "")
	cfg.DurationSeconds, cfg.Workers = 1, 1
	err := NewEngine("t", cfg, testLimits()).Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "neither grpc.reflection.v1 nor v1alpha") || !strings.Contains(err.Error(), "--proto") {
		t.Fatalf("no reflection: %v", err)
	}
}

// targetProto is the test service as .proto source, split over two files
// so the import path is exercised, with a well-known import.
const targetProto = `syntax = "proto3";
package brench.target;
import "brench/msgs.proto";
service Target {
  rpc Echo(EchoRequest) returns (EchoReply);
  rpc Stream(EchoRequest) returns (stream EchoReply);
  rpc Collect(stream EchoRequest) returns (EchoReply);
  rpc Chat(stream EchoRequest) returns (stream EchoReply);
}
`

const msgsProto = `syntax = "proto3";
package brench.target;
import "google/protobuf/timestamp.proto";
message EchoRequest {
  string message = 1;
  int32 delay_ms = 2;
  int32 code = 3;
  int32 stall_every_s = 4;
  int32 stall_for_ms = 5;
  int32 count = 6;
  int32 interval_ms = 7;
  google.protobuf.Timestamp at = 8;
}
message EchoReply { string message = 1; }
`

func writeProtos(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "brench"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{"brench/target.proto": targetProto, "brench/msgs.proto": msgsProto} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, filepath.Join(dir, "brench", "target.proto")
}

func TestGRPCProtoFiles(t *testing.T) {
	dir, file := writeProtos(t)
	addr := grpcServerWith(t, prototarget.ServerOptions{NoReflectionV1: true, NoReflectionV1Alpha: true})
	cfg := streamCfg(addr, prototarget.GRPCStreamMethod, `{"count":2,"at":"2026-01-01T00:00:00Z"}`)
	cfg.GRPC.ProtoFiles, cfg.GRPC.ImportPaths = []string{file}, []string{dir}
	cfg.DurationSeconds, cfg.Workers = 1, 2
	fr := runEngine(t, cfg)
	if fr.Metrics.TotalRequests == 0 || fr.Metrics.FailedRequests != 0 || fr.Stream.Messages != 2*fr.Stream.Streams {
		t.Fatalf("total %d errors %v stream %+v", fr.Metrics.TotalRequests, fr.Errors, fr.Stream)
	}
	// A bad import path names the problem.
	cfg.GRPC.ImportPaths = []string{t.TempDir()}
	if err := NewEngine("t", cfg, testLimits()).Start(context.Background()); err == nil || !strings.Contains(err.Error(), "--proto") {
		t.Fatalf("bad import path: %v", err)
	}
}

func TestInlineDescriptorsForRemoteRuns(t *testing.T) {
	dir, file := writeProtos(t)
	addr := grpcServerWith(t, prototarget.ServerOptions{NoReflectionV1: true, NoReflectionV1Alpha: true})
	cfg := grpcCfg(addr, `{"message":"x"}`)
	cfg.GRPC.ProtoFiles, cfg.GRPC.ImportPaths = []string{file}, []string{dir}
	if err := CheckRemoteConfig(cfg); err == nil {
		t.Fatal("a config naming .proto files must be refused from remote callers")
	}
	in, err := InlineDescriptors(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.GRPC.DescriptorSet) == 0 || in.GRPC.ProtoFiles != nil || in.GRPC.ImportPaths != nil || len(cfg.GRPC.ProtoFiles) != 1 {
		t.Fatalf("inline: %+v (original must be untouched: %+v)", in.GRPC, cfg.GRPC)
	}
	if err := CheckRemoteConfig(in); err != nil {
		t.Fatalf("inline descriptors are data, not paths: %v", err)
	}
	in.DurationSeconds, in.Workers = 1, 1
	if fr := runEngine(t, in); fr.Metrics.TotalRequests == 0 || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("inline run: %v", fr.Errors)
	}
}

func TestMergePartialsAddsStreams(t *testing.T) {
	addr := grpcServer(t)
	var parts []*Partial
	var msgs, streams, gaps int64
	for range 2 {
		cfg := streamCfg(addr, prototarget.GRPCStreamMethod, `{"count":4,"intervalMs":2}`)
		cfg.DurationSeconds, cfg.Workers = 1, 2
		e := NewEngine("t", cfg, testLimits())
		if err := e.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitDone(t, e, 10*time.Second)
		p := e.Partial()
		if p.Stream == nil {
			t.Fatal("partial without stream totals")
		}
		msgs += p.Stream.Messages
		streams += p.Stream.Streams
		gaps += p.Stream.Gap.Count
		parts = append(parts, p)
	}
	cfg := streamCfg(addr, prototarget.GRPCStreamMethod, "")
	fr, err := MergePartials(models.Test{ID: "m", Config: cfg}, parts)
	if err != nil {
		t.Fatal(err)
	}
	if fr.Stream == nil || fr.Stream.Messages != msgs || fr.Stream.Streams != streams || fr.Stream.Gap.Count != gaps {
		t.Fatalf("merged %+v, want %d messages %d streams %d gaps", fr.Stream, msgs, streams, gaps)
	}
	if fr.Environment.Protocol != "grpc server-streaming" {
		t.Fatalf("merged protocol %q", fr.Environment.Protocol)
	}
}

// The live view carries the stream counters while a streaming run is going
// (for the dashboard's stream rows) and the final ones after; unary has none.
func TestLiveViewHasStreamCounters(t *testing.T) {
	addr := grpcServer(t)
	cfg := streamCfg(addr, prototarget.GRPCStreamMethod, `{"count":4,"intervalMs":5}`)
	cfg.DurationSeconds, cfg.Workers = 2, 2
	e := NewEngine("t", cfg, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var mid *models.StreamStats
	for time.Now().Before(deadline) {
		v := e.Live()
		if v.Done {
			break
		}
		if v.Stream != nil && v.Stream.Messages > 0 {
			mid = v.Stream
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if mid == nil || mid.Kind != models.GRPCServerStream || mid.Messages != 4*mid.Streams || mid.FirstMessage == nil {
		t.Fatalf("live stream %+v", mid)
	}
	waitDone(t, e, 15*time.Second)
	if v := e.Live(); v.Stream == nil || v.Stream.Streams < mid.Streams {
		t.Fatalf("final live stream %+v, mid %+v", v.Stream, mid)
	}

	u := NewEngine("u", grpcCfg(addr, `{"message":"x"}`), testLimits())
	if u.Live().Stream != nil {
		t.Fatal("unary run has no stream counters")
	}
}
