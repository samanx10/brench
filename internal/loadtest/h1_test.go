package loadtest

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// h1Client is a client the way a sender builds it: h1Transport in front of
// a plain net/http transport, no Client.Timeout.
func h1Client() (*http.Client, *h1Transport) {
	fb := &http.Transport{IdleConnTimeout: 90 * time.Second, MaxIdleConnsPerHost: 4, DisableCompression: true}
	tr := &h1Transport{pool: newH1Pool(fb, (&net.Dialer{Timeout: 5 * time.Second}).DialContext)}
	return &http.Client{Transport: tr}, tr
}

// connCounter counts the connections a test server accepted.
func connCounter(srv *httptest.Server) *atomic.Int64 {
	var n atomic.Int64
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			n.Add(1)
		}
	}
	return &n
}

func getBody(t *testing.T, c *http.Client, req *http.Request) (int, string) {
	t.Helper()
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, string(b)
}

func TestH1KeepAliveAndBodies(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chunked":
			w.Write([]byte("abc"))
			w.(http.Flusher).Flush() // forces chunked encoding
			w.Write([]byte("def"))
		case "/close":
			w.Header().Set("Connection", "close")
			w.Write([]byte("bye"))
		case "/empty":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Write([]byte("ok"))
		}
	}))
	conns := connCounter(srv)
	srv.Start()
	defer srv.Close()
	c, tr := h1Client()
	defer tr.pool.abort()

	for i := 0; i < 20; i++ {
		req, _ := http.NewRequest("GET", srv.URL+"/", nil)
		if code, body := getBody(t, c, req); code != 200 || body != "ok" {
			t.Fatalf("got %d %q", code, body)
		}
	}
	if n := conns.Load(); n != 1 {
		t.Fatalf("20 keep-alive requests used %d connections, want 1", n)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/chunked", nil)
	if _, body := getBody(t, c, req); body != "abcdef" {
		t.Fatalf("chunked body %q", body)
	}
	req, _ = http.NewRequest("HEAD", srv.URL+"/", nil)
	getBody(t, c, req)
	req, _ = http.NewRequest("GET", srv.URL+"/empty", nil)
	if code, _ := getBody(t, c, req); code != 204 {
		t.Fatalf("status %d", code)
	}
	if n := conns.Load(); n != 1 {
		t.Fatalf("chunked, HEAD and 204 responses cost new connections: %d", n)
	}
	for i := 0; i < 3; i++ {
		req, _ = http.NewRequest("GET", srv.URL+"/close", nil)
		if _, body := getBody(t, c, req); body != "bye" {
			t.Fatalf("body %q", body)
		}
	}
	// the first goes on the kept-alive connection, each later one dials
	if n := conns.Load(); n != 3 {
		t.Fatalf("after 3 Connection: close responses: %d connections, want 3", n)
	}
}

// A body that is not read to its end cannot be skipped: the connection is
// closed and the next request dials a new one (and still works).
func TestH1UnreadBodyClosesConnection(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(big))
	}))
	conns := connCounter(srv)
	srv.Start()
	defer srv.Close()
	c, tr := h1Client()
	defer tr.pool.abort()
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest("GET", srv.URL, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.CopyN(io.Discard, resp.Body, 1000); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if n := conns.Load(); n != 3 {
		t.Fatalf("%d connections, want 3 (one per partly read body)", n)
	}
}

// rawServer answers each connection with handle, for responses net/http's
// server would not send.
func rawServer(t *testing.T, handle func(c net.Conn, br *bufio.Reader)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				handle(c, bufio.NewReader(c))
			}()
		}
	}()
	return "http://" + ln.Addr().String()
}

// A keep-alive connection the server closed while it sat idle: a GET is
// retried on a new connection, as net/http does.
func TestH1RetriesStaleConnection(t *testing.T) {
	var accepted atomic.Int64
	url := rawServer(t, func(c net.Conn, br *bufio.Reader) {
		accepted.Add(1)
		if _, err := http.ReadRequest(br); err != nil {
			return
		}
		// keep-alive response, then close without saying so
		io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
		time.Sleep(20 * time.Millisecond)
	})
	c, tr := h1Client()
	defer tr.pool.abort()
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest("GET", url, nil)
		if code, body := getBody(t, c, req); code != 200 || body != "ok" {
			t.Fatalf("request %d: %d %q", i, code, body)
		}
		time.Sleep(60 * time.Millisecond) // let the server close it
	}
	if n := accepted.Load(); n != 3 {
		t.Fatalf("%d connections, want 3", n)
	}
}

func TestH1SkipsInterimResponses(t *testing.T) {
	url := rawServer(t, func(c net.Conn, br *bufio.Reader) {
		if _, err := http.ReadRequest(br); err != nil {
			return
		}
		io.WriteString(c, "HTTP/1.1 103 Early Hints\r\nLink: </a.css>\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	})
	c, tr := h1Client()
	defer tr.pool.abort()
	req, _ := http.NewRequest("GET", url, nil)
	if code, body := getBody(t, c, req); code != 200 || body != "ok" {
		t.Fatalf("got %d %q", code, body)
	}
}

func TestH1Eligible(t *testing.T) {
	_, tr := h1Client()
	p := tr.pool
	p.https["h1:443"] = h1HTTP1
	p.https["h2:443"] = h1HTTP2
	cases := []struct {
		method, url, body string
		header            string
		want              bool
	}{
		{"GET", "http://x/", "", "", true},
		{"HEAD", "http://x/", "", "", true},
		{"OPTIONS", "http://x/", "", "", true},
		{"GET", "https://x/", "", "", false},  // not probed: ALPN may choose HTTP/2
		{"GET", "https://h2/", "", "", false}, // negotiates h2: stays on net/http
		{"GET", "https://h1/", "", "", true},  // negotiates HTTP/1.1
		{"POST", "https://h1/", "a=1", "", true},
		{"GET", "https://h1/", "", "Connection", false}, // Upgrade: net/http offers no ALPN
		{"POST", "http://x/", "a=1", "", true},          // sent, but never resent once written
		{"DELETE", "http://x/", "", "", true},
		{"POST", "http://x/", "a=1", "Idempotency-Key", true},
		{"PUT", "http://x/", "a=1", "X-Idempotency-Key", true},
		{"GET", "http://x/", "", "Expect", false},
		{"POST", "http://x/", strings.Repeat("a", h1MaxBody+1), "", false}, // net/http reads while it writes
		{"CONNECT", "http://x/", "", "", false},
	}
	for _, c := range cases {
		var body io.Reader
		if c.body != "" {
			body = strings.NewReader(c.body)
		}
		req, _ := http.NewRequest(c.method, c.url, body)
		switch c.header {
		case "":
		case "Connection":
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
		default:
			req.Header.Set(c.header, "1")
		}
		if got := p.eligible(req); got != c.want {
			t.Errorf("%s %s header %q: eligible %v, want %v", c.method, c.url, c.header, got, c.want)
		}
	}
	req, _ := http.NewRequest("GET", "http://x/", io.NopCloser(strings.NewReader("x"))) // no GetBody
	if p.eligible(req) {
		t.Error("a GET whose body cannot be rewound must not take the direct path")
	}
	req, _ = http.NewRequest("POST", "http://x/", io.NopCloser(strings.NewReader("x")))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("x")), nil }
	req.ContentLength = -1 // unknown length: Request.Write sends it chunked
	if !p.eligible(req) {
		t.Error("a rewindable body of unknown length should take the direct path (chunked)")
	}
}

// The deadline covers the response head and the body; the error is a
// timeout, as Client.Timeout's is.
func TestH1Deadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/body" {
			w.Write([]byte("start"))
			w.(http.Flusher).Flush()
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	c, tr := h1Client()
	defer tr.pool.abort()

	tr.deadline = time.Now().Add(150 * time.Millisecond)
	req, _ := http.NewRequest("GET", srv.URL+"/head", nil)
	t0 := time.Now()
	_, err := c.Do(req)
	if err == nil || categorizeError(err) != "timeout" {
		t.Fatalf("slow head: err %v (category %q), want a timeout", err, categorizeError(err))
	}
	if d := time.Since(t0); d > 3*time.Second {
		t.Fatalf("timeout took %v", d)
	}

	tr.deadline = time.Now().Add(150 * time.Millisecond)
	req, _ = http.NewRequest("GET", srv.URL+"/body", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err == nil || categorizeError(err) != "timeout" {
		t.Fatalf("slow body: err %v (category %q), want a timeout", err, categorizeError(err))
	}
}

// abort (the run context ending) fails a request in flight at once.
func TestH1Abort(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	c, tr := h1Client()
	ctx, cancel := context.WithCancel(context.Background())
	context.AfterFunc(ctx, tr.pool.abort)
	errc := make(chan error, 1)
	go func() {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
		_, err := c.Do(req)
		errc <- err
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("aborted request succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("abort did not end the request in flight")
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
	if _, err := c.Do(req); !errors.Is(err, context.Canceled) {
		t.Fatalf("request after abort: %v, want context.Canceled", err)
	}
}

// The same trace hooks fire as with net/http, so phases are measured alike.
func TestH1TraceHooks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(10 * time.Millisecond)
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	for _, mode := range []string{"h1", "nethttp"} {
		var mu sync.Mutex
		var events []string
		add := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
		trace := &httptrace.ClientTrace{
			ConnectStart:         func(_, _ string) { add("connectStart") },
			ConnectDone:          func(_, _ string, _ error) { add("connectDone") },
			GotConn:              func(i httptrace.GotConnInfo) { add(map[bool]string{true: "reused", false: "new"}[i.Reused]) },
			WroteRequest:         func(httptrace.WroteRequestInfo) { add("wrote") },
			GotFirstResponseByte: func() { add("firstByte") },
		}
		var c *http.Client
		if mode == "h1" {
			var tr *h1Transport
			c, tr = h1Client()
			defer tr.pool.abort()
		} else {
			c = &http.Client{Transport: &http.Transport{}}
		}
		ctx := httptrace.WithClientTrace(context.Background(), trace)
		for i := 0; i < 2; i++ {
			req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
			getBody(t, c, req)
		}
		got := strings.Join(events, ",")
		want := "connectStart,connectDone,new,wrote,firstByte,reused,wrote,firstByte"
		if got != want {
			t.Errorf("%s: hooks %s, want %s", mode, got, want)
		}
	}
}

// The engine measures the same numbers through either client: a target
// with a fixed 20 ms delay reads about 20 ms at p50 in latency and TTFB, with
// one connection per worker, all requests successful.
func TestH1EngineMatchesNetHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	defer func(v bool) { useH1 = v }(useH1)
	for _, h1 := range []bool{true, false} {
		useH1 = h1
		fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5})
		m := fr.Metrics
		if m.TotalRequests < 40 || m.FailedRequests != 0 {
			t.Fatalf("h1=%v: %d requests, %d failed", h1, m.TotalRequests, m.FailedRequests)
		}
		if m.P50LatencyMs < 19 || m.P50LatencyMs > 40 {
			t.Errorf("h1=%v: p50 %.2f ms, want about 20", h1, m.P50LatencyMs)
		}
		if fr.Phases == nil || fr.Phases.NewConns != 4 {
			t.Errorf("h1=%v: phases %+v, want 4 new connections", h1, fr.Phases)
			continue
		}
		if p := fr.Phases.TTFB.P50; p < 19 || p > 40 {
			t.Errorf("h1=%v: ttfb p50 %.2f ms, want about 20", h1, p)
		}
	}
}

// Redirects are followed by http.Client in front of h1Transport, within the
// same limits; a POST takes the net/http path and is still measured.
func TestH1EngineRedirectAndPost(t *testing.T) {
	var posts atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST":
			posts.Add(1)
			io.Copy(io.Discard, r.Body)
			w.Write([]byte("posted"))
		case r.URL.Path == "/from":
			http.Redirect(w, r, "/to", http.StatusFound)
		default:
			w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()
	fr := runEngine(t, models.TestConfig{URL: srv.URL + "/from", DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5})
	if fr.Metrics.FailedRequests != 0 || fr.StatusCodes[200] == 0 || fr.StatusCodes[302] != 0 {
		t.Fatalf("redirect run: failed %d, status %v", fr.Metrics.FailedRequests, fr.StatusCodes)
	}
	fr = runEngine(t, models.TestConfig{URL: srv.URL + "/p", Method: "POST", Body: "a=1", DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5})
	if fr.Metrics.FailedRequests != 0 || fr.Metrics.TotalRequests == 0 || posts.Load() < fr.Metrics.TotalRequests {
		t.Fatalf("post run: %d requests, %d failed, server saw %d", fr.Metrics.TotalRequests, fr.Metrics.FailedRequests, posts.Load())
	}
}

// Connections are pooled across senders the way net/http pools them: a
// constant-rate run with many more senders than requests in flight opens
// about as many connections as are in flight, not one per sender.
func TestH1EnginePoolsAcrossSenders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Millisecond)
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	defer func(v bool) { useH1 = v }(useH1)
	for _, h1 := range []bool{true, false} {
		useH1 = h1
		fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Executor: models.ExecutorConstantRate,
			RequestsPerSecond: 300, MaxInFlight: 300, TimeoutSeconds: 5})
		if fr.Metrics.FailedRequests != 0 || fr.Metrics.TotalRequests < 250 {
			t.Fatalf("h1=%v: %d requests, %d failed", h1, fr.Metrics.TotalRequests, fr.Metrics.FailedRequests)
		}
		// ~300 senders; at 300/s and ~1 ms each about one request is in
		// flight at a time. Allow for a slow machine bunching arrivals.
		if fr.Phases == nil || fr.Phases.NewConns > 60 {
			t.Errorf("h1=%v: %+v new connections for ~1 request in flight", h1, fr.Phases)
		}
		t.Logf("h1=%v: %d new connections", h1, fr.Phases.NewConns)
	}
}

// The bytes on the wire are the same through net/http, through h1 with a
// prepared (pre-formatted) request and through h1 formatting each request.
func TestH1WireBytesMatchNetHTTP(t *testing.T) {
	var mu sync.Mutex
	var first []string
	url := rawServer(t, func(c net.Conn, br *bufio.Reader) {
		for {
			var raw strings.Builder
			req, err := http.ReadRequest(bufio.NewReader(io.TeeReader(br, &raw)))
			if err != nil {
				return
			}
			io.Copy(io.Discard, req.Body)
			mu.Lock()
			first = append(first, raw.String())
			mu.Unlock()
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
		}
	})
	cfg := models.TestConfig{URL: url + "/items?x=1", Method: "PUT", Body: `{"a":1}`,
		Headers: map[string]string{"Idempotency-Key": "k1", "X-Test": "v"}, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5}
	defer func(v bool) { useH1 = v }(useH1)
	var got []string
	for _, h1 := range []bool{false, true} {
		useH1 = h1
		mu.Lock()
		first = nil
		mu.Unlock()
		e := NewEngine("w", cfg, testLimits())
		if err := e.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		e.Wait()
		mu.Lock()
		if len(first) < 2 {
			mu.Unlock()
			t.Fatalf("h1=%v: server saw %d requests", h1, len(first))
		}
		got = append(got, first[0], first[1])
		mu.Unlock()
	}
	for i := 1; i < len(got); i++ {
		if got[i] != got[0] {
			t.Fatalf("request %d on the wire differs:\n%q\nwant\n%q", i, got[i], got[0])
		}
	}
	// formatRequest (the prepared bytes h1 sends) is Request.Write's output
	if p, err := newPlan(cfg); err == nil {
		req, _ := http.NewRequest(cfg.Method, cfg.URL, strings.NewReader(cfg.Body))
		req.Header = p.steps[0].header
		if string(formatRequest(req)) != got[0] {
			t.Fatalf("formatRequest:\n%q\nwant\n%q", formatRequest(req), got[0])
		}
	}
}
