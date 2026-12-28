package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestMCPBinaryOverPipes builds the real binary, starts `brench mcp` as an
// MCP host would and drives initialize -> tools/list -> tools/call
// run_benchmark against a loopback target on 127.0.0.1:18140-18149.
func TestMCPBinaryOverPipes(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "brench")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	var ln net.Listener
	for p := 18140; p <= 18149 && ln == nil; p++ {
		ln, _ = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
	}
	if ln == nil {
		t.Fatal("no free port in 18140-18149")
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	cmd := exec.Command(bin, "mcp", "--allow-private", "--store-path", filepath.Join(dir, "runs.json"), "--log-level", "info")
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	out := bufio.NewReader(stdout)

	send := func(id int, method string, params any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := stdin.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
		for {
			line, err := out.ReadBytes('\n')
			if err != nil {
				t.Fatalf("read: %v (stderr: %s)", err, stderr.String())
			}
			var m map[string]any
			if err := json.Unmarshal(line, &m); err != nil {
				t.Fatalf("stdout line is not JSON-RPC: %q", line)
			}
			if m["method"] != nil {
				continue // notification
			}
			if fmt.Sprint(m["id"]) != fmt.Sprint(id) {
				t.Fatalf("reply id %v, want %d", m["id"], id)
			}
			if m["error"] != nil {
				t.Fatalf("%s: %v", method, m["error"])
			}
			return m["result"].(map[string]any)
		}
	}

	init := send(1, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "e2e", "version": "0"}})
	if init["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize: %v", init)
	}
	_, _ = stdin.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"))
	tools := send(2, "tools/list", map[string]any{})["tools"].([]any)
	if len(tools) != 8 {
		t.Fatalf("tools/list: %d tools", len(tools))
	}
	start := time.Now()
	res := send(3, "tools/call", map[string]any{"name": "run_benchmark", "arguments": map[string]any{
		"url": "http://" + ln.Addr().String() + "/", "requestsPerSecond": 200, "durationSeconds": 2, "allowPrivate": true}})
	if res["isError"] == true {
		t.Fatalf("run_benchmark: %v", res["content"])
	}
	sc := res["structuredContent"].(map[string]any)
	if n := sc["requests"].(float64); n < 300 {
		t.Errorf("requests = %v, want ~400", n)
	}
	if p, err := os.Stat(sc["reportPath"].(string)); err != nil || p.Size() == 0 {
		t.Errorf("report file: %v", err)
	}
	t.Logf("run_benchmark took %s: %v req, p99 %v ms", time.Since(start).Round(time.Millisecond), sc["requests"], sc["latencyMs"].(map[string]any)["p99"])

	// Closing stdin ends the server cleanly.
	stdin.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("exit: %v (stderr: %s)", err, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not exit after stdin closed")
	}
	if !strings.Contains(stderr.String(), "serving on stdio") {
		t.Errorf("logs did not go to stderr: %q", stderr.String())
	}
}

func TestMCPHelp(t *testing.T) {
	var out, errb strings.Builder
	a := New(BuildInfo{Version: "t"}, &out, &errb)
	if code := a.Main([]string{"help", "mcp"}); code != ExitOK || !strings.Contains(out.String(), "claude mcp add") {
		t.Fatalf("help mcp: %d %q", code, out.String())
	}
	if code := a.Main([]string{"mcp", "extra"}); code != ExitUsage {
		t.Fatalf("mcp extra arg: %d", code)
	}
}
