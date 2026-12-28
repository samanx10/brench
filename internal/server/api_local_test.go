package server

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"testing"
)

// localServer is a test server with private targets blocked, served on a
// real loopback listener (so s.loopback is set the way Serve sets it).
func localServer(t *testing.T, setup func(s *Server)) (*Server, string) {
	t.Helper()
	s := newTestServer()
	s.limits.AllowPrivate = false
	if setup != nil {
		setup(s)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(ln)
	t.Cleanup(func() { s.httpServer.Close() })
	return s, "http://" + ln.Addr().String()
}

func postLocal(t *testing.T, base string, body string, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, base+"/api/local-targets", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

// On a plain loopback serve the page may allow local targets for the
// session, the next run's limits carry it, and it can be turned off again.
func TestLocalTargetsToggle(t *testing.T) {
	s, base := localServer(t, nil)
	if s.runLimits().AllowPrivate {
		t.Fatal("private targets allowed before the switch")
	}
	resp, err := http.Get(base + "/api/capabilities")
	if err != nil {
		t.Fatal(err)
	}
	var caps struct {
		AllowPrivate bool           `json:"allowPrivate"`
		Local        map[string]any `json:"localTargets"`
		Demo         struct {
			Usable bool `json:"usable"`
		} `json:"demo"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&caps)
	resp.Body.Close()
	if caps.AllowPrivate || caps.Demo.Usable || caps.Local["toggle"] != true {
		t.Fatalf("capabilities before: %+v", caps)
	}

	code, m := postLocal(t, base, `{"allow":true}`, map[string]string{"Origin": base})
	if code != http.StatusOK || m["allowed"] != true || m["session"] != true {
		t.Fatalf("allow: %d %v", code, m)
	}
	if !s.runLimits().AllowPrivate || s.limits.AllowPrivate {
		t.Fatal("the switch must change run limits only, not the server's own")
	}
	code, m = postLocal(t, base, `{"allow":false}`, nil)
	if code != http.StatusOK || m["allowed"] != false {
		t.Fatalf("block again: %d %v", code, m)
	}
	if s.runLimits().AllowPrivate {
		t.Fatal("still allowed after turning it off")
	}
}

// Wherever someone other than this machine's user could reach the switch,
// it is refused and the page gets the restart command instead.
func TestLocalTargetsRefused(t *testing.T) {
	cases := []struct {
		name  string
		setup func(s *Server)
		hdr   map[string]string
		code  int
	}{
		{"network listener", func(s *Server) { s.config.Host, s.config.Port = "0.0.0.0", "9000" }, nil, http.StatusForbidden},
		{"allowed hosts", func(s *Server) { s.config.AllowedHosts = "bench.lan" }, nil, http.StatusForbidden},
		{"cors", func(s *Server) { s.config.CORSAllowOrigins = "https://dash.example" }, nil, http.StatusForbidden},
		{"relayed by a proxy", nil, map[string]string{"X-Forwarded-For": "203.0.113.9"}, http.StatusForbidden},
		{"another site's page", nil, map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"started with --allow-private", func(s *Server) { s.limits.AllowPrivate = true }, nil, http.StatusConflict},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, base := localServer(t, c.setup)
			if c.name == "network listener" {
				s.loopback.Store(false) // as on 0.0.0.0
			}
			code, m := postLocal(t, base, `{"allow":true}`, c.hdr)
			if code != c.code {
				t.Fatalf("status %d, want %d (%v)", code, c.code, m)
			}
			if c.code == http.StatusForbidden && c.name != "another site's page" {
				if m["restart"] == nil || m["error"] == nil {
					t.Errorf("refusal without a reason or a restart command: %v", m)
				}
			}
			if c.name != "started with --allow-private" && s.runLimits().AllowPrivate {
				t.Error("refused, yet private targets are allowed")
			}
		})
	}
}

func TestLocalTargetsBadBody(t *testing.T) {
	_, base := localServer(t, nil)
	for _, b := range []string{``, `{}`, `{"allow":"yes"}`, `not json`} {
		if code, _ := postLocal(t, base, b, nil); code != http.StatusBadRequest {
			t.Errorf("body %q: %d, want 400", b, code)
		}
	}
}

func TestRestartCommand(t *testing.T) {
	cases := []struct{ host, port, want string }{
		{"127.0.0.1", "8080", "brench serve --allow-private"},
		{"127.0.0.1", "20400", "brench serve --allow-private --port 20400"},
		{"::1", "8080", "brench serve --allow-private --host ::1"},
	}
	for _, c := range cases {
		s := newTestServer()
		s.config.Host, s.config.Port = c.host, c.port
		if got := s.restartCommand(); got != c.want {
			t.Errorf("%s:%s: %q, want %q", c.host, c.port, got, c.want)
		}
	}
}

// The page may allow this machine only (scope "loopback"): the next run's
// limits allow loopback and keep the private network blocked; the demo on the
// loopback listener becomes usable; an unknown scope is refused.
func TestLocalTargetsLoopbackScope(t *testing.T) {
	s, base := localServer(t, nil)
	code, m := postLocal(t, base, `{"allow":true,"scope":"loopback"}`, nil)
	if code != http.StatusOK || m["allowed"] != false || m["loopback"] != true || m["scope"] != "loopback" || m["session"] != true {
		t.Fatalf("allow loopback: %d %v", code, m)
	}
	l := s.runLimits()
	if l.AllowPrivate || !l.AllowLoopback {
		t.Fatalf("run limits after the loopback switch: %+v", l)
	}
	if s.limits.AllowLoopback {
		t.Fatal("the switch must not change the server's own limits")
	}
	resp, err := http.Get(base + "/api/capabilities")
	if err != nil {
		t.Fatal(err)
	}
	var caps struct {
		AllowLoopback bool `json:"allowLoopback"`
		Demo          struct {
			Usable bool `json:"usable"`
		} `json:"demo"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&caps)
	resp.Body.Close()
	if !caps.AllowLoopback || !caps.Demo.Usable {
		t.Errorf("capabilities after the loopback switch: %+v", caps)
	}
	// widen to the private network, then off again
	if code, m = postLocal(t, base, `{"allow":true,"scope":"private"}`, nil); code != http.StatusOK || m["allowed"] != true || m["scope"] != "private" {
		t.Fatalf("allow private: %d %v", code, m)
	}
	if code, m = postLocal(t, base, `{"allow":false}`, nil); code != http.StatusOK || m["loopback"] != false || m["scope"] != "" {
		t.Fatalf("off: %d %v", code, m)
	}
	if code, _ = postLocal(t, base, `{"allow":true,"scope":"lan"}`, nil); code != http.StatusBadRequest {
		t.Errorf("unknown scope: %d", code)
	}
	if l := s.runLimits(); l.AllowLoopback || l.AllowPrivate {
		t.Errorf("a refused request changed the limits: %+v", l)
	}
}

// A server started with --allow-loopback says so, offers the private-network
// switch on top, and its restart commands name both flags.
func TestLocalTargetsLoopbackFromFlag(t *testing.T) {
	s, base := localServer(t, func(s *Server) { s.limits.AllowLoopback = true })
	_ = s
	resp, err := http.Get(base + "/api/local-targets")
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if st["loopback"] != true || st["allowed"] != false || st["loopbackFromFlag"] != true || st["toggle"] != true {
		t.Fatalf("state: %v", st)
	}
	if st["restart"] != "brench serve --allow-private" || st["restartLoopback"] != "brench serve --allow-loopback" {
		t.Errorf("restart commands: %v / %v", st["restart"], st["restartLoopback"])
	}
	if code, m := postLocal(t, base, `{"allow":false}`, nil); code != http.StatusOK || m["loopback"] != true {
		t.Errorf("turning the page switch off must keep the flag's loopback: %d %v", code, m)
	}
}

// The terminal commands the page shows name the narrowest switch: this
// machine only for loopback targets, the private network as soon as one
// target is on it, nothing for public targets.
func TestWebPrivateFlag(t *testing.T) {
	got := runWebModule(t, `
const { privateFlag } = await import('./js/local.js');
process.stdout.write(JSON.stringify([
  privateFlag(['https://example.com/']),
  privateFlag(['http://127.0.0.1:8080/', 'http://localhost:3000/', 'http://[::1]:9/', 'http://api.localhost/']),
  privateFlag(['http://127.0.0.1:8080/', 'http://10.0.0.5/']),
  privateFlag(['http://172.20.1.1/']), privateFlag(['http://169.254.169.254/']), privateFlag(['http://100.64.0.1/']),
  privateFlag(['http://0.0.0.0:8080/']), privateFlag(['127.0.0.1:50051']), privateFlag(['http://[fd00::1]/']),
]));`)
	want := `["","--allow-loopback","--allow-private","--allow-private","--allow-private","--allow-private","--allow-private","--allow-loopback","--allow-private"]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
