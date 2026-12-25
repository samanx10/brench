package server

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A container listens on 0.0.0.0 with its port published on the host's
// loopback: the loopback-listener guard does not apply, so ALLOWED_HOSTS
// must refuse a DNS-rebinding Host.
func TestAllowedHostsOnWildcardListener(t *testing.T) {
	s := newTestServer()
	s.config.AllowedHosts = "loopback, bench.internal."
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(ln)
	t.Cleanup(func() { s.httpServer.Close() })
	s.loopback.Store(false) // as on 0.0.0.0
	base := "http://" + ln.Addr().String()
	get := func(path, host string) int {
		req, _ := http.NewRequest(http.MethodGet, base+path, nil)
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for host, refused := range map[string]bool{
		"localhost:8080":           false,
		"127.0.0.1:8080":           false,
		"[::1]:8080":               false,
		"Bench.Internal:8080":      false,
		"rebind.evil.example:8080": true,
		"10.0.0.5:8080":            true,
	} {
		if c := get("/api/runs", host); (c == http.StatusForbidden) != refused {
			t.Errorf("Host %s: %d, want refused=%v", host, c, refused)
		}
	}
	if c := get("/readyz", "10.0.0.5:8080"); c != http.StatusOK {
		t.Errorf("probe with a pod-IP Host: %d", c)
	}
}

func TestHostAllowed(t *testing.T) {
	cases := []struct {
		list, host string
		want       bool
	}{
		{"*", "anything:1", true},
		{"loopback", "app.localhost", true},
		{"loopback", "example.com", false},
		{"10.0.0.5", "10.0.0.5:8080", true},
		{"[fd00::1]", "[fd00::1]:8080", true},
		{" , ", "localhost", false},
	}
	for _, c := range cases {
		if got := hostAllowed(c.list, c.host); got != c.want {
			t.Errorf("hostAllowed(%q, %q) = %v", c.list, c.host, got)
		}
	}
}

// On a loopback listener --allowed-hosts adds names (a reverse proxy's); it
// does not take localhost away. Other names stay refused, and a listed name
// still needs the same origin (or --cors) for a POST.
func TestAllowedHostsOnLoopbackListener(t *testing.T) {
	s := newTestServer()
	s.config.AllowedHosts = "bench.lan"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(ln)
	t.Cleanup(func() { s.httpServer.Close() })
	base := "http://" + ln.Addr().String()
	do := func(method, path, host, origin string) int {
		req, _ := http.NewRequest(method, base+path, strings.NewReader("{}"))
		req.Host = host
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, tc := range []struct {
		host    string
		refused bool
	}{{"localhost:1", false}, {"127.0.0.1:1", false}, {"bench.lan:8080", false}, {"rebind.evil.example", true}} {
		if c := do(http.MethodGet, "/api/capabilities", tc.host, ""); (c == http.StatusForbidden) != tc.refused {
			t.Errorf("Host %s: %d, want refused=%v", tc.host, c, tc.refused)
		}
	}
	if c := do(http.MethodPost, "/api/tests", "bench.lan:8080", "http://evil.example"); c != http.StatusForbidden {
		t.Errorf("cross-origin POST through an allowed Host: %d, want 403", c)
	}
	s.config.CORSAllowOrigins = "http://evil.example"
	if c := do(http.MethodPost, "/api/tests", "bench.lan:8080", "http://evil.example"); c == http.StatusForbidden {
		t.Errorf("--cors origin refused: %d", c)
	}
	// The capabilities name the demo on the listener itself.
	var caps struct {
		Demo struct{ URL string } `json:"demo"`
	}
	resp, err := http.Get(base + "/api/capabilities")
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&caps)
	resp.Body.Close()
	if caps.Demo.URL != base+"/demo" {
		t.Errorf("demo url %q, want %s/demo", caps.Demo.URL, base)
	}
}

// The demo target answers this machine only, whatever --allowed-hosts and
// --cors open.
func TestDemoAnswersThisMachineOnly(t *testing.T) {
	s := newTestServer()
	s.config.AllowedHosts = "*"
	s.config.CORSAllowOrigins = "*"
	h := s.Handler()
	for addr, want := range map[string]int{"127.0.0.1:5000": 200, "[::1]:5000": 200, "203.0.113.9:5000": 403, "10.0.0.7:5000": 403} {
		req := httptest.NewRequest(http.MethodGet, "/demo?ms=0", nil)
		req.RemoteAddr = addr
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("peer %s: /demo = %d, want %d", addr, w.Code, want)
		}
	}
}
