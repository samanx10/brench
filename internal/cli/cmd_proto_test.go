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
	if md := stdout.String(); !strings.Contains(md, "WebSocket echo ws://") || !strings.Contains(md, "message round trip") {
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
	if code != ExitOK {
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
		{[]string{"grpc", "example.com:443", "--method", "a.B/C", "--agents", "127.0.0.1:1"}, "HTTP only"},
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
