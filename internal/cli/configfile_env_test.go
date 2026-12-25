package cli

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/prototarget"
)

func TestExpandEnv(t *testing.T) {
	env := map[string]string{"TOKEN": "abc", "B": "x y"}
	get := func(k string) string { return env[k] }
	cases := []struct{ in, want, err string }{
		{"plain", "plain", ""},
		{"Bearer ${env:TOKEN}", "Bearer abc", ""},
		{"${env:TOKEN}-${env:B}", "abc-x y", ""},
		{"$${env:TOKEN}", "${env:TOKEN}", ""},
		{"a $${env:X} ${env:TOKEN}", "a ${env:X} abc", ""},
		{"${env:MISSING}", "", "MISSING is not set"},
		{"${env:TOKEN", "", "unterminated"},
		{"${env:1BAD}", "", "not a valid environment variable name"},
		{"${HOME} and $TOKEN", "${HOME} and $TOKEN", ""},
	}
	for _, tc := range cases {
		got, err := expandEnv(tc.in, get)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q: err %v, want %q", tc.in, err, tc.err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%q: got %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestConfigFileEnvExpansion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	body := "url: https://example.com/?k=${env:K}\nheaders:\n  Authorization: Bearer ${env:T}\nbody: '{\"p\":\"${env:T}\"}'\nscenario:\n  steps:\n    - url: https://example.com/${env:K}\n      headers:\n        X-Key: ${env:K}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"K": "kk", "T": "tt"}
	cfg, err := LoadConfigFileEnv(path, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	st := cfg.Scenario.Steps[0]
	if cfg.URL != "https://example.com/?k=kk" || cfg.Headers["Authorization"] != "Bearer tt" || cfg.Body != `{"p":"tt"}` || st.URL != "https://example.com/kk" || st.Headers["X-Key"] != "kk" {
		t.Fatalf("expanded %+v", cfg)
	}
	delete(env, "K")
	_, err = LoadConfigFileEnv(path, func(k string) string { return env[k] })
	if err == nil || !strings.Contains(err.Error(), "c.yaml") || !strings.Contains(err.Error(), "url") {
		t.Fatalf("missing K: %v", err)
	}
	// brench run reports it as a usage error.
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "-f", path}); code != ExitUsage || !strings.Contains(errb.String(), "${env:K}") {
		t.Fatalf("run: exit %d %s", code, errb)
	}
}

// ${env:NAME} also fills websocket.message and grpc.data in config files;
// the filled payload never reaches the JSON report (sizes only).
func TestConfigFileEnvInProtocolPayloads(t *testing.T) {
	dir := t.TempDir()
	wsPath := filepath.Join(dir, "ws.yaml")
	if err := os.WriteFile(wsPath, []byte("protocol: websocket\nurl: ws://127.0.0.1:1/ws\nwebsocket:\n  message: 'auth ${env:T}'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfigFileEnv(wsPath, func(k string) string { return map[string]string{"T": "tt"}[k] })
	if err != nil || cfg.WebSocket.Message != "auth tt" {
		t.Fatalf("ws: %+v %v", cfg.WebSocket, err)
	}
	if _, err := LoadConfigFileEnv(wsPath, func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), "websocket.message") {
		t.Fatalf("missing T: %v", err)
	}

	gs, err := prototarget.NewGRPCServer(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = gs.Serve(ln) }()
	defer gs.Stop()
	gPath := filepath.Join(dir, "g.yaml")
	conf := "protocol: grpc\nurl: " + ln.Addr().String() + "\nworkers: 1\ndurationSeconds: 1\ngrpc:\n  method: " + prototarget.GRPCMethod + "\n  plaintext: true\n  data: '{\"message\":\"${env:SECRET_MSG}\"}'\n"
	if err := os.WriteFile(gPath, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "g.json")
	a, _, errb, _ := testApp(t)
	a.getenv = func(k string) string { return map[string]string{"SECRET_MSG": "s3cret-msg"}[k] }
	if code := a.Main([]string{"run", "-f", gPath, "--allow-private", "--json", out}); code != ExitOK {
		t.Fatalf("run: exit %d %s", code, errb)
	}
	r := readResult(t, out)
	if r.Metrics.TotalRequests == 0 || r.Metrics.FailedRequests != 0 || !strings.HasPrefix(r.Test.Config.GRPC.Data, "[redacted") {
		t.Fatalf("total %d errors %v data %q", r.Metrics.TotalRequests, r.Errors, r.Test.Config.GRPC.Data)
	}
	if raw, _ := os.ReadFile(out); strings.Contains(string(raw), "s3cret-msg") {
		t.Fatal("the filled grpc.data landed in the JSON report")
	}
}
