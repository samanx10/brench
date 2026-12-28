package cli

import (
	"encoding/json"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/prototarget"
)

func readResult(t *testing.T, path string) models.FinalResult {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r models.FinalResult
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWSCommand(t *testing.T) {
	srv := httptest.NewServer(prototarget.WSHandler(time.Now()))
	defer srv.Close()
	u := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/echo"
	out := filepath.Join(t.TempDir(), "ws.json")
	a, stdout, stderr, _ := testApp(t)
	code := a.Main([]string{"ws", u, "--message", "ping", "--expect", "ping", "--rate-per-conn", "20", "-c", "5", "-d", "1s", "--allow-private", "--json", out, "--md", "-"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	r := readResult(t, out)
	c := r.Test.Config
	if c.Protocol != models.ProtocolWebSocket || c.RequestsPerSecond != 100 || c.MaxInFlight != 5 || c.WebSocket.Expect != "[redacted: 4 bytes]" || c.WebSocket.Message != "[redacted: 4 bytes]" {
		t.Fatalf("config %+v", c)
	}
	if r.Metrics.FailedRequests != 0 || r.Metrics.TotalRequests+r.Metrics.DroppedIterations != 100 {
		t.Fatalf("total %d errors %v", r.Metrics.TotalRequests, r.Errors)
	}
	if md := stdout.String(); !strings.Contains(md, "WebSocket echo ws://") || !strings.Contains(md, "Each message is one round trip") ||
		!strings.Contains(md, "| Messages | Throughput") || !strings.Contains(md, " msg/s |") || strings.Contains(md, "req/s") {
		t.Fatalf("markdown:\n%s", md)
	}
}

func TestGRPCCommand(t *testing.T) {
	s, err := prototarget.NewGRPCServer(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	defer s.Stop()
	out := filepath.Join(t.TempDir(), "g.json")
	a, stdout, stderr, _ := testApp(t)
	code := a.Main([]string{"grpc", ln.Addr().String(), "--plaintext", "--method", prototarget.GRPCMethod, "--data", `{"message":"x","code":5}`,
		"-H", "x-team: perf", "-c", "2", "-d", "1s", "--allow-private", "--json", out})
	if code != ExitAssertions { // every call fails with NotFound, on purpose
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	r := readResult(t, out)
	if r.Metrics.TotalRequests == 0 || r.Errors["grpc NotFound"] != r.Metrics.TotalRequests || r.Environment.Protocol != "grpc unary" {
		t.Fatalf("total %d errors %v env %+v", r.Metrics.TotalRequests, r.Errors, r.Environment)
	}
	if !strings.Contains(stdout.String(), "gRPC brench.target.Target/Echo") {
		t.Fatalf("report:\n%s", stdout)
	}
}

func TestProtoCommandUsage(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"ws", "ws://example.com/", "--mesage", "x"}, "did you mean --message"},
		{[]string{"ws", "ws://example.com/", "--message", "x", "--rate", "5", "--rate-per-conn", "2"}, "not both"},
		{[]string{"ws", "ws://example.com/", "--message", "x", "-f", "a.yaml"}, "drop -f"},
		{[]string{"ws", "ws://127.0.0.1:1/", "--message", "x"}, "private"},
		{[]string{"grpc", "example.com:443"}, "needs a method"},
		{[]string{"grpc", "example.com:443", "--method", "a.B/C", "-b", "x"}, "HTTP flags"},
		{[]string{"grpc", "example.com:443", "--method", "a.B/C", "--plaintext", "--insecure"}, "one of them"},
		{[]string{"grpc", "--method", "a.B/C"}, "missing target"},
		{[]string{"grpc", "example.com:443", "--method", "a.B/C", "--proto", "a.proto", "--protoset", "a.pb"}, "not both"},
		{[]string{"grpc", "example.com:443", "--method", "a.B/C", "--import-path", "x"}, "needs --proto"},
		{[]string{"grpc", "example.com:443", "--method", "a.B/C", "--stream-messages", "0"}, "positive number of messages per stream"},
		{[]string{"grpc", "example.com:443", "--method", "a.B/C", "--stream-rate", "x"}, "--stream-rate must be"},
		{[]string{"grpc", "example.com:443", "--method", "a.B/C", "--stream-mesages", "2"}, "did you mean --stream-messages"},
	}
	for _, c := range cases {
		a, _, stderr, _ := testApp(t)
		if code := a.Main(c.args); code != ExitUsage || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%v: exit %d, stderr %q, want %q", c.args, code, stderr, c.want)
		}
	}
	for _, args := range [][]string{{"help", "ws"}, {"help", "grpc"}, {"ws"}, {"grpc", "--help"}} {
		a, out, _, _ := testApp(t)
		if code := a.Main(args); code != ExitOK || !strings.Contains(out.String(), "Usage:") {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

func TestRunConfigFileWithProtocol(t *testing.T) {
	srv := httptest.NewServer(prototarget.WSHandler(time.Now()))
	defer srv.Close()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "ws.yaml")
	y := "url: ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/echo\nprotocol: websocket\nwebsocket:\n  message: hi\nworkers: 2\ndurationSeconds: 1\n"
	if err := os.WriteFile(cfgPath, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "r.json")
	a, _, stderr, _ := testApp(t)
	if code := a.Main([]string{"run", "-f", cfgPath, "--allow-private", "--json", out, "-q"}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	if r := readResult(t, out); r.Metrics.TotalRequests == 0 || r.Metrics.FailedRequests != 0 {
		t.Fatalf("total %d errors %v", r.Metrics.TotalRequests, r.Errors)
	}
}

func grpcTestServer(t *testing.T) string {
	t.Helper()
	s, err := prototarget.NewGRPCServerWith(time.Now(), prototarget.ServerOptions{NoReflectionV1: true, NoReflectionV1Alpha: true})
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

const cliTargetProto = `syntax = "proto3";
package brench.target;
message EchoRequest {
  string message = 1;
  int32 delay_ms = 2;
  int32 code = 3;
  int32 stall_every_s = 4;
  int32 stall_for_ms = 5;
  int32 count = 6;
  int32 interval_ms = 7;
}
message EchoReply { string message = 1; }
service Target {
  rpc Echo(EchoRequest) returns (EchoReply);
  rpc Stream(EchoRequest) returns (stream EchoReply);
  rpc Collect(stream EchoRequest) returns (EchoReply);
  rpc Chat(stream EchoRequest) returns (stream EchoReply);
}
`

func writeTargetProto(t *testing.T) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "api"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "api", "target.proto"), []byte(cliTargetProto), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestGRPCStreamCommandWithProto(t *testing.T) {
	dir := writeTargetProto(t)
	out := filepath.Join(t.TempDir(), "s.json")
	a, stdout, stderr, _ := testApp(t)
	code := a.Main([]string{"grpc", grpcTestServer(t), "--plaintext", "--method", prototarget.GRPCStreamMethod,
		"--proto", filepath.Join(dir, "api", "target.proto"), "--import-path", dir,
		"--data", `{"count":50,"intervalMs":1}`, "--stream-messages", "4", "--rate", "20", "-d", "1s", "--allow-private", "--json", out, "--md", "-"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	r := readResult(t, out)
	if r.Stream == nil || r.Stream.Kind != models.GRPCServerStream || r.Stream.Messages != 4*r.Stream.Streams || r.Metrics.FailedRequests != 0 {
		t.Fatalf("stream %+v errors %v", r.Stream, r.Errors)
	}
	g := r.Test.Config.GRPC
	if len(g.ProtoFiles) != 1 || g.ProtoFiles[0] != "target.proto" || g.ImportPaths != nil || g.StreamMessages != 4 {
		t.Fatalf("stored grpc config %+v: paths must be reduced to file names", g)
	}
	md := stdout.String()
	if !strings.Contains(md, "Streams (server-streaming)") || !strings.Contains(md, "Gap between messages") || !strings.Contains(md, "server-streaming gRPC call") {
		t.Fatalf("markdown:\n%s", md)
	}
}

func TestGRPCBidiTerminalReport(t *testing.T) {
	a, _, stderr, _ := testApp(t)
	addr := grpcTestServer(t)
	dir := writeTargetProto(t)
	code := a.Main([]string{"grpc", addr, "--plaintext", "--method", prototarget.GRPCChatMethod, "--proto", filepath.Join(dir, "api", "target.proto"),
		"--import-path", dir, "--stream-rate", "20", "-c", "2", "-d", "1s", "--allow-private"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
}

func TestDistGRPCWithProtoSendsDescriptorsInline(t *testing.T) {
	dir := writeTargetProto(t)
	a1, fp1 := tlsTestAgent(t, "127.0.0.1:18620")
	a2, fp2 := tlsTestAgent(t, "127.0.0.1:18621")
	out := filepath.Join(t.TempDir(), "d.json")
	app, stdout, stderr, _ := testApp(t)
	code := app.Main([]string{"grpc", grpcTestServer(t), "--plaintext", "--method", prototarget.GRPCCollectMethod,
		"--proto", "api/target.proto", "--import-path", dir, "--stream-messages", "3",
		"--rate", "20", "-d", "1s", "--allow-private",
		"--agents", a1 + "#" + fp1 + "," + a2 + "#" + fp2, "--agent-token", "t", "--json", out})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	r := readResult(t, out)
	if r.Stream == nil || r.Stream.Kind != models.GRPCClientStream || r.Stream.Messages != 3*r.Stream.Streams || r.Metrics.FailedRequests != 0 {
		t.Fatalf("stream %+v errors %v", r.Stream, r.Errors)
	}
	if n := r.Metrics.TotalRequests + r.Metrics.DroppedIterations; n != 20 {
		t.Fatalf("sent + dropped = %d, want 20 over both agents", n)
	}
	if len(r.Environment.Agents) != 2 || r.Test.Config.GRPC.DescriptorSet != nil {
		t.Fatalf("agents %d, descriptorSet stored %d bytes", len(r.Environment.Agents), len(r.Test.Config.GRPC.DescriptorSet))
	}
	// The per-agent lines speak the protocol: calls/s and calls, not req/s.
	if e := stderr.String(); !strings.Contains(e, " calls/s  clock") || !strings.Contains(e, " calls  completed") || strings.Contains(e, "req/s") {
		t.Fatalf("agent lines:\n%s", e)
	}
}

// A server that offers reflection only to authenticated clients: -H is
// sent as metadata on the reflection requests too, and never lands in the
// JSON report.
func TestGRPCReflectionSendsHeaders(t *testing.T) {
	s, err := prototarget.NewGRPCServerWith(time.Now(), prototarget.ServerOptions{ReflectionToken: "s3cret-token"})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	defer s.Stop()
	args := []string{"grpc", ln.Addr().String(), "--plaintext", "--method", prototarget.GRPCMethod, "--data", `{"message":"x"}`, "-c", "1", "-d", "1s", "--allow-private"}

	a, _, stderr, _ := testApp(t)
	if code := a.Main(args); code == ExitOK || !strings.Contains(stderr.String(), "Unauthenticated") || !strings.Contains(stderr.String(), "-H") {
		t.Fatalf("without the header: exit %d\n%s", code, stderr)
	}
	out := filepath.Join(t.TempDir(), "g.json")
	a, _, stderr, _ = testApp(t)
	if code := a.Main(append(args, "-H", "authorization: Bearer s3cret-token", "--json", out)); code != ExitOK {
		t.Fatalf("with the header: exit %d\n%s", code, stderr)
	}
	r := readResult(t, out)
	if r.Metrics.TotalRequests == 0 || r.Metrics.FailedRequests != 0 {
		t.Fatalf("total %d errors %v", r.Metrics.TotalRequests, r.Errors)
	}
	raw, _ := os.ReadFile(out)
	if strings.Contains(string(raw), "s3cret") {
		t.Fatal("the authorization metadata landed in the JSON report")
	}
}

// The dev-loop guide says ws and grpc take --no-save and --exec like run;
// both were "unknown flag".
func TestWSTakesLoopFlags(t *testing.T) {
	srv := httptest.NewServer(prototarget.WSHandler(time.Now()))
	defer srv.Close()
	u := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/echo"
	a, _, errb, hist := loopApp(t, nil)
	if code := a.Main([]string{"ws", u, "--message", "ping", "-n", "3", "-c", "1", "--allow-private", "-q", "--no-save"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if _, err := os.Stat(hist); err == nil {
		t.Error("--no-save: the ws run was saved")
	}
	// --wait-for parses (and is checked) like run's: it needs --exec
	a, _, errb, _ = loopApp(t, nil)
	if code := a.Main([]string{"ws", u, "--message", "ping", "-n", "3", "--allow-private", "-q", "--wait-for", "127.0.0.1:1"}); code != ExitUsage || strings.Contains(errb.String(), "unknown flag") {
		t.Fatalf("--wait-for: exit %d: %s", code, errb)
	}
}

// An unknown --method or a --data that does not fit the request message is
// a usage error (exit 2) with a pointer to --list, not "run failed to
// start" (exit 3): the server answered, the flags were wrong.
func TestGRPCUsageErrors(t *testing.T) {
	addr := grpcTestServer(t)
	protoDir := writeTargetProto(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--method", "brench.target.Target/Nope"}, "grpc: service brench.target.Target has no method Nope (brench grpc HOST:PORT --list shows the methods)"},
		{[]string{"--method", "brench.nope.Svc/Echo"}, "grpc: service brench.nope.Svc not found (brench grpc HOST:PORT --list"},
		{[]string{"--method", "brench.target.Target/Echo", "--data", `{"nope": 1}`}, "grpc: --data does not match brench.target.EchoRequest"},
	} {
		args := append([]string{"grpc", addr, "--plaintext", "--allow-private", "-n", "1", "--no-save", "--proto", filepath.Join(protoDir, "api", "target.proto"), "--import-path", protoDir}, tc.args...)
		a, _, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitUsage || !strings.Contains(errb.String(), tc.want) || strings.Contains(errb.String(), "failed to start") {
			t.Errorf("%v: exit %d, stderr %q, want %q", tc.args, code, errb.String(), tc.want)
		}
	}
	// a server that is not there is still the run failing (exit 3)
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"grpc", "127.0.0.1:1", "--plaintext", "--allow-private", "-n", "1", "--no-save", "--method", "brench.target.Target/Echo"}); code != ExitRunFailed {
		t.Errorf("no server: exit %d, stderr %q", code, errb.String())
	}
}
