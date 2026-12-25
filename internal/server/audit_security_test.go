package server

import (
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/models"
)

func quietTarget(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(srv.Close)
	return srv
}

func stopAll(s *Server) {
	s.mu.Lock()
	var es []interface {
		Stop()
		Wait()
	}
	for _, e := range s.engines {
		es = append(es, e)
	}
	s.mu.Unlock()
	for _, e := range es {
		e.Stop()
		e.Wait()
	}
}

// A web page could start runs with a text/plain form POST (no CORS
// preflight) and, with the old "*" default, read the whole API.
func TestCrossOriginWritesRefused(t *testing.T) {
	target := quietTarget(t)
	s := newTestServer()
	h := s.Handler()
	t.Cleanup(func() { stopAll(s) })
	body := `{"url":"` + target.URL + `","workers":1,"durationSeconds":1}`
	post := func(origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/tests", strings.NewReader(body))
		req.Header.Set("Content-Type", "text/plain")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("https://evil.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST: %d %s", rec.Code, rec.Body)
	}
	if rec := post("http://example.com"); rec.Code != http.StatusCreated { // httptest's Host: same origin
		t.Fatalf("same-origin POST: %d %s", rec.Code, rec.Body)
	}
	stopAll(s)
	// GETs are not refused, but no CORS header lets another origin read them.
	req := httptest.NewRequest(http.MethodGet, "/api/tests", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("GET: %d ACAO %q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}

	// An origin listed in --cors may write and read.
	cfg := config.Default()
	cfg.Limits = models.DefaultLimits()
	cfg.Limits.AllowPrivate = true
	cfg.StorePath = ""
	cfg.CORSAllowOrigins = "https://ui.example"
	s2 := NewWithConfig(cfg, nil)
	t.Cleanup(func() { stopAll(s2) })
	req = httptest.NewRequest(http.MethodPost, "/api/tests", strings.NewReader(body))
	req.Header.Set("Origin", "https://ui.example")
	rec = httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || rec.Header().Get("Access-Control-Allow-Origin") != "https://ui.example" {
		t.Fatalf("listed origin: %d ACAO %q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}
	if config.Default().CORSAllowOrigins != "" {
		t.Fatal("CORS default must be same origin only")
	}
}

// On a loopback listener a DNS-rebinding page reaches the API under its own
// name: same origin as far as the browser knows.
func TestLoopbackListenerRefusesForeignHost(t *testing.T) {
	s := newTestServer()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(ln)
	t.Cleanup(func() { s.httpServer.Close() })
	base := "http://" + ln.Addr().String()
	get := func(host string) int {
		req, _ := http.NewRequest(http.MethodGet, base+"/health", nil)
		if host != "" {
			req.Host = host
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := get(""); c != http.StatusOK {
		t.Fatalf("loopback Host: %d", c)
	}
	if c := get("localhost:8080"); c != http.StatusOK {
		t.Fatalf("localhost Host: %d", c)
	}
	if c := get("rebind.evil.example:8080"); c != http.StatusForbidden {
		t.Fatalf("foreign Host: %d", c)
	}
}

// X-Forwarded-For from a non-loopback peer was trusted: one client got
// past the 10 runs/minute limit with a new header value per request.
func TestClientIPIgnoresForwardedHeadersFromRemotePeers(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "198.51.100.7:4000"
	r.Header.Set("X-Forwarded-For", "203.0.113.1")
	r.Header.Set("X-Real-IP", "203.0.113.2")
	if ip := clientIP(r); ip != "198.51.100.7" {
		t.Fatalf("remote peer: %s", ip)
	}
	r.RemoteAddr = "127.0.0.1:4000" // a proxy on this machine
	if ip := clientIP(r); ip != "203.0.113.1" {
		t.Fatalf("loopback proxy: %s", ip)
	}
}

// History and the API kept Authorization, Cookie, URL userinfo and query
// secrets as sent (AGENTS.md principle 5).
func TestHistoryRedactsCredentials(t *testing.T) {
	target := quietTarget(t)
	s := newTestServer()
	h := s.Handler()
	u := strings.Replace(target.URL, "http://", "http://bob:pw-secret@", 1) + "/x?api_key=qs-secret&page=2"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tests", strings.NewReader(
		`{"url":"`+u+`","workers":1,"durationSeconds":1,"headers":{"Authorization":"Bearer hdr-secret","Cookie":"sid=cookie-secret","Accept":"text/plain"}}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	s.mu.Lock()
	e := s.current
	s.mu.Unlock()
	e.Wait()
	for d := time.Now().Add(5 * time.Second); s.store.Count() == 0 && time.Now().Before(d); {
		time.Sleep(20 * time.Millisecond)
	}
	for _, path := range []string{"/api/tests", "/api/tests/" + e.ID(), "/api/tests/" + e.ID() + "/results"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		for _, sec := range []string{"hdr-secret", "cookie-secret", "qs-secret", "pw-secret"} {
			if strings.Contains(rec.Body.String(), sec) {
				t.Errorf("%s returns %s", path, sec)
			}
		}
		if !strings.Contains(rec.Body.String(), "page=2") || !strings.Contains(rec.Body.String(), "text/plain") {
			t.Errorf("%s lost ordinary values: %s", path, rec.Body)
		}
	}
	fr, _ := s.store.Get(e.ID())
	if a := fr.Test.Config.Headers["Authorization"]; a != "[redacted]" {
		t.Errorf("stored Authorization %q", a)
	}
}

// The 30 s ping goroutine of /ws/tests/{id} never ended: one goroutine and
// ticker leaked per connection.
func TestWSPingGoroutineEndsWithTheConnection(t *testing.T) {
	target := quietTarget(t)
	s := newTestServer()
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/api/tests", "application/json", strings.NewReader(`{"url":"`+target.URL+`","workers":1,"durationSeconds":30}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	defer stopAll(s)
	s.mu.Lock()
	id := s.current.ID()
	s.mu.Unlock()
	ws := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tests/" + id
	for range 20 {
		c, _, err := websocket.DefaultDialer.Dial(ws, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _, _ = c.ReadMessage()
		c.Close()
	}
	leaked := 0
	for d := time.Now().Add(5 * time.Second); time.Now().Before(d); time.Sleep(100 * time.Millisecond) {
		buf := make([]byte, 1<<22)
		n := runtime.Stack(buf, true)
		if leaked = strings.Count(string(buf[:n]), "server.(*Server).handleWebSocket.func"); leaked < 5 {
			return
		}
	}
	t.Fatalf("%d handleWebSocket goroutines alive after 20 clients left", leaked)
}

// Concurrent POSTs all passed the "one active test" check before any of
// them claimed the slot.
func TestOnlyOneTestStartsUnderConcurrentCreates(t *testing.T) {
	target := quietTarget(t)
	for range 5 {
		s := newTestServer()
		h := s.Handler()
		const n = 8
		var wg sync.WaitGroup
		codes := make(chan int, n)
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				req := httptest.NewRequest(http.MethodPost, "/api/tests", strings.NewReader(`{"url":"`+target.URL+`","workers":1,"durationSeconds":5}`))
				req.RemoteAddr = "198.51.100." + strconv.Itoa(i) + ":1"
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				codes <- rec.Code
			}()
		}
		close(start)
		wg.Wait()
		close(codes)
		created := 0
		for c := range codes {
			if c == http.StatusCreated {
				created++
			}
		}
		stopAll(s)
		if created != 1 {
			t.Fatalf("%d tests created concurrently; exactly one may start", created)
		}
	}
}
