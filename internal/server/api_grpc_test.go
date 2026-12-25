package server

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/prototarget"
	"github.com/samanx10/brench/internal/store"
)

func startGRPCTarget(t *testing.T) string {
	t.Helper()
	gs, err := prototarget.NewGRPCServer(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = gs.Serve(ln) }()
	t.Cleanup(gs.Stop)
	return ln.Addr().String()
}

func getMethods(t *testing.T, s *Server, query string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/grpc/methods?"+query, nil))
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

func TestGRPCMethodsDiscoversByReflection(t *testing.T) {
	addr := startGRPCTarget(t)
	s := newTestServer()
	code, body := getMethods(t, s, "target="+addr+"&plaintext=1")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	ms, _ := body["methods"].([]any)
	var m map[string]any
	streaming := map[string]bool{}
	kinds := map[string]string{}
	for _, x := range ms {
		mm := x.(map[string]any)
		name, _ := mm["name"].(string)
		if strings.HasPrefix(name, "grpc.reflection.") {
			t.Fatalf("reflection itself is listed: %v", ms)
		}
		streaming[name], _ = mm["streaming"].(bool)
		kinds[name], _ = mm["kind"].(string)
		if name == prototarget.GRPCMethod {
			m = mm
		}
	}
	// Echo (unary) plus the streaming methods Stream, Collect and Chat.
	if len(ms) != 4 || m == nil || m["input"] != "brench.target.EchoRequest" || streaming[prototarget.GRPCMethod] || !streaming["brench.target.Target/Chat"] {
		t.Fatalf("methods = %v", ms)
	}
	// The web form shows the stream fields each kind uses.
	if kinds[prototarget.GRPCMethod] != "unary" || kinds["brench.target.Target/Stream"] != "server-streaming" ||
		kinds["brench.target.Target/Collect"] != "client-streaming" || kinds["brench.target.Target/Chat"] != "bidi-streaming" {
		t.Fatalf("kinds = %v", kinds)
	}
	tpl, _ := m["template"].(string)
	var fields map[string]any
	if err := json.Unmarshal([]byte(tpl), &fields); err != nil {
		t.Fatalf("template is not JSON: %v\n%s", err, tpl)
	}
	if _, ok := fields["delayMs"]; !ok || fields["message"] != "" {
		t.Fatalf("template fields = %v", fields)
	}
}

func TestGRPCMethodsRefusesPrivateTarget(t *testing.T) {
	addr := startGRPCTarget(t)
	limits := models.DefaultLimits()
	limits.AllowPrivate = false
	s := New(limits, nil)
	if m, _ := store.NewMemoryStore(10); m != nil {
		s.store = m
	}
	for _, target := range []string{addr, "localhost:18550", "10.0.0.1:443"} {
		code, body := getMethods(t, s, "target="+target+"&plaintext=1")
		if code != http.StatusBadRequest || !strings.Contains(body["error"].(string), "private") {
			t.Errorf("%s: %d %v, want 400 naming the private-address rule", target, code, body)
		}
	}
	for _, q := range []string{"target=", "target=http://example.com:443", "target=example.com", "target=example.com:443&plaintext=1&insecure=1"} {
		if code, body := getMethods(t, s, q); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v, want 400", q, code, body)
		}
	}
}

func TestGRPCMethodsTimesOut(t *testing.T) {
	// A listener that accepts and never speaks HTTP/2.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var conns []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns = append(conns, c)
		}
	}()
	old := grpcDiscoverTimeout
	grpcDiscoverTimeout = 300 * time.Millisecond
	defer func() { grpcDiscoverTimeout = old }()
	s := newTestServer()
	start := time.Now()
	code, body := getMethods(t, s, "target="+ln.Addr().String()+"&plaintext=1")
	if code != http.StatusGatewayTimeout || !strings.Contains(body["error"].(string), "did not answer") {
		t.Fatalf("%d %v, want 504", code, body)
	}
	if el := time.Since(start); el > 3*time.Second {
		t.Fatalf("took %v, want about the 300 ms timeout", el)
	}
}

func startGRPCTargetWithToken(t *testing.T, token string) string {
	t.Helper()
	gs, err := prototarget.NewGRPCServerWith(time.Now(), prototarget.ServerOptions{ReflectionToken: token})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = gs.Serve(ln) }()
	t.Cleanup(gs.Stop)
	return ln.Addr().String()
}

func postMethods(t *testing.T, s *Server, body string) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/grpc/methods", strings.NewReader(body)))
	return w.Code, w.Body.String()
}

// Servers that list their methods only to authenticated clients: POST
// carries headers as metadata; they are never echoed back.
func TestGRPCMethodsSendsMetadata(t *testing.T) {
	addr := startGRPCTargetWithToken(t, "s3cret-token")
	s := newTestServer()
	code, body := getMethods(t, s, "target="+addr+"&plaintext=1")
	if code == http.StatusOK || !strings.Contains(body["error"].(string), "Unauthenticated") || !strings.Contains(body["error"].(string), "metadata") {
		t.Fatalf("without metadata: %d %v", code, body)
	}
	code, out := postMethods(t, s, `{"target":"`+addr+`","plaintext":true,"headers":{"Authorization":"Bearer wrong"}}`)
	if code == http.StatusOK || strings.Contains(out, "wrong") {
		t.Fatalf("wrong token: %d %s", code, out)
	}
	code, out = postMethods(t, s, `{"target":"`+addr+`","plaintext":true,"headers":{"Authorization":"Bearer s3cret-token"}}`)
	if code != http.StatusOK || !strings.Contains(out, prototarget.GRPCMethod) || strings.Contains(out, "s3cret") {
		t.Fatalf("with metadata: %d %s", code, out)
	}
	for _, bad := range []string{`{"target":"` + addr + `","headers":{"grpc-timeout":"1S"}}`, `{"target":"` + addr + `","headers":{"bad key":"x"}}`, `{"target":"` + addr + `","nope":1}`, `not json`} {
		if code, out := postMethods(t, s, bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, code, out)
		}
	}
	// History stays empty: discovery stores nothing.
	if list, _, _ := s.store.List(10, 0); len(list) != 0 {
		t.Fatalf("discovery stored %d tests", len(list))
	}
}

// ${env:NAME} in discovery headers follows the run rules: filled only with
// --expand-env and only for --env-allow names.
func TestGRPCMethodsExpandsEnvOnlyWhenAllowed(t *testing.T) {
	addr := startGRPCTargetWithToken(t, "s3cret-token")
	withEnv(t, map[string]string{"TOKEN": "s3cret-token", "OTHER": "s3cret-token"})
	s := newTestServer()
	body := `{"target":"` + addr + `","plaintext":true,"headers":{"authorization":"Bearer ${env:TOKEN}"}}`
	if code, out := postMethods(t, s, body); code == http.StatusOK {
		t.Fatalf("expanded without --expand-env: %s", out)
	}
	s.config.ExpandEnv, s.config.EnvAllow = true, []string{"TOKEN"}
	if code, out := postMethods(t, s, body); code != http.StatusOK || strings.Contains(out, "s3cret") {
		t.Fatalf("allowed: %d %s", code, out)
	}
	code, out := postMethods(t, s, strings.Replace(body, "TOKEN", "OTHER", 1))
	if code != http.StatusBadRequest || !strings.Contains(out, "allowlist") {
		t.Fatalf("not allowed: %d %s", code, out)
	}
}
