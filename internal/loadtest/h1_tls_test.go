package loadtest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// helloLog records what each TLS ClientHello offered.
type helloLog struct {
	mu     sync.Mutex
	hellos []string // "sni alpn,alpn"
}

func (h *helloLog) add(chi *tls.ClientHelloInfo) {
	h.mu.Lock()
	h.hellos = append(h.hellos, chi.ServerName+" "+strings.Join(chi.SupportedProtos, ","))
	h.mu.Unlock()
}

func (h *helloLog) list() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.hellos)
}

// tlsServer is an httptest TLS server that records ClientHellos and the
// protocol of every request; h2 turns HTTP/2 on.
func tlsServer(t *testing.T, h2 bool, delay time.Duration) (*httptest.Server, *helloLog, *sync.Map) {
	t.Helper()
	hl := &helloLog{}
	var protos sync.Map // proto -> *atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := protos.LoadOrStore(r.Proto, new(atomic.Int64))
		n.(*atomic.Int64).Add(1)
		time.Sleep(delay)
		w.Write([]byte("ok"))
	}))
	srv.EnableHTTP2 = h2
	srv.TLS = &tls.Config{GetConfigForClient: func(chi *tls.ClientHelloInfo) (*tls.Config, error) {
		hl.add(chi)
		return nil, nil
	}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, hl, &protos
}

func trustServer(srv *httptest.Server) *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return &tls.Config{RootCAs: pool}
}

func protoCounts(m *sync.Map) map[string]int64 {
	out := map[string]int64{}
	m.Range(func(k, v any) bool { out[k.(string)] = v.(*atomic.Int64).Load(); return true })
	return out
}

// runTLSEngine runs cfg trusting srv, with the direct path on or off.
func runTLSEngine(t *testing.T, cfg models.TestConfig, srv *httptest.Server, h1 bool) (models.FinalResult, *Engine) {
	t.Helper()
	defer func(v bool) { useH1 = v }(useH1)
	useH1 = h1
	e := NewEngine("tls", cfg, testLimits())
	e.tlsConfig = trustServer(srv)
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, time.Duration(cfg.DurationSeconds+cfg.TimeoutSeconds+5)*time.Second)
	return e.FinalResult(), e
}

// HTTPS against an HTTP/1.1 server reads the same through both clients: a
// 20 ms handler is about 20 ms at p50 in latency and TTFB, one TLS
// handshake per connection, the same ClientHello (SNI and ALPN offer, h2
// included), HTTP/1.1 on every request. h1 adds one probe handshake before
// the run, which is not measured.
func TestH1EngineHTTPSMatchesNetHTTP(t *testing.T) {
	srv, hl, protos := tlsServer(t, false, 20*time.Millisecond)
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5}
	var hellos [2][]string
	for i, h1 := range []bool{false, true} {
		hl.mu.Lock()
		hl.hellos = nil
		hl.mu.Unlock()
		protos.Clear()
		fr, e := runTLSEngine(t, cfg, srv, h1)
		m, p := fr.Metrics, fr.Phases
		if m.TotalRequests < 40 || m.FailedRequests != 0 {
			t.Fatalf("h1=%v: %d requests, %d failed %v", h1, m.TotalRequests, m.FailedRequests, fr.Errors)
		}
		// the handler sleeps 20 ms: p50 cannot be below it, and only a badly
		// loaded machine (a parallel test run) adds more than ~100 ms on top
		if m.P50LatencyMs < 19 || m.P50LatencyMs > 150 {
			t.Errorf("h1=%v: p50 %.2f ms, want about 20", h1, m.P50LatencyMs)
		}
		// h1 dials one connection per worker. net/http hands a connection
		// returned by one worker to another that is still dialling
		// (wantConn), so on a slow machine (-race) a worker can start on a
		// returned connection and fewer than 4 count as new; each new one
		// still has its own handshake.
		// net/http can also finish a dial nobody waits for any more (the
		// worker took a returned connection meanwhile); the per-dial
		// recorder counts that connection too, so under -race on a slow
		// runner it may open a few more than one per worker.
		wantMin, wantMax := int64(4), int64(4)
		if !h1 {
			wantMin, wantMax = 1, 8
		}
		if p == nil || p.NewConns < wantMin || p.NewConns > wantMax || p.TLS.Count != p.NewConns || p.TLS.P50 <= 0 {
			t.Fatalf("h1=%v: phases %+v, want %d to %d new connections with a TLS handshake each", h1, p, wantMin, wantMax)
		}
		if v := p.TTFB.P50; v < 19 || v > 150 {
			t.Errorf("h1=%v: ttfb p50 %.2f ms, want about 20", h1, v)
		}
		if c := protoCounts(protos); len(c) != 1 || c["HTTP/1.1"] != m.TotalRequests {
			t.Errorf("h1=%v: protocols %v for %d requests, want HTTP/1.1 only", h1, c, m.TotalRequests)
		}
		hellos[i] = hl.list()
		addr := strings.TrimPrefix(srv.URL, "https://")
		if h1 {
			if got := e.h1.https[addr]; got != h1HTTP1 {
				t.Errorf("probe recorded %d for %s, want HTTP/1.1", got, addr)
			}
			if len(hellos[i]) != 5 { // 4 connections + the probe
				t.Errorf("h1: %d handshakes, want 5 (4 + probe): %v", len(hellos[i]), hellos[i])
			}
		} else if n := int64(len(hellos[i])); n < p.NewConns {
			// net/http may also dial a connection no request ends up
			// using (it lost the race to a returned one), so the server
			// can see more handshakes than new connections, never fewer.
			t.Errorf("net/http: %d handshakes for %d new connections: %v", n, p.NewConns, hellos[i])
		}
	}
	if len(hellos[0]) == 0 || len(hellos[1]) == 0 || hellos[0][0] != hellos[1][0] || !strings.HasSuffix(hellos[0][0], " h2,http/1.1") {
		t.Errorf("ClientHello differs: net/http %v, h1 %v", hellos[0], hellos[1])
	}
	for _, h := range hellos[1] {
		if h != hellos[0][0] {
			t.Errorf("h1 ClientHello %q, net/http %q", h, hellos[0][0])
		}
	}
}

// A server that negotiates h2 keeps getting HTTP/2: the probe sees h2 and
// every request stays on net/http.
func TestH1EngineH2ServerKeepsHTTP2(t *testing.T) {
	srv, _, protos := tlsServer(t, true, time.Millisecond)
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5}
	for _, h1 := range []bool{false, true} {
		protos.Clear()
		fr, e := runTLSEngine(t, cfg, srv, h1)
		if fr.Metrics.TotalRequests == 0 || fr.Metrics.FailedRequests != 0 {
			t.Fatalf("h1=%v: %d requests, %d failed", h1, fr.Metrics.TotalRequests, fr.Metrics.FailedRequests)
		}
		if c := protoCounts(protos); len(c) != 1 || c["HTTP/2.0"] != fr.Metrics.TotalRequests {
			t.Errorf("h1=%v: protocols %v, want HTTP/2.0 only", h1, c)
		}
		if h1 {
			addr := strings.TrimPrefix(srv.URL, "https://")
			if got := e.h1.https[addr]; got != h1HTTP2 {
				t.Errorf("probe recorded %d, want h2", got)
			}
			if n := len(e.h1.open); n != 0 {
				t.Errorf("%d direct connections open, want none", n)
			}
		}
	}
}

// Over https the trace hooks fire in net/http's order: connect, TLS
// handshake start and done, then GotConn, wrote, first byte; a reused
// connection has no handshake. The response carries the TLS state.
func TestH1TraceHooksTLS(t *testing.T) {
	srv, _, _ := tlsServer(t, false, 5*time.Millisecond)
	addr := strings.TrimPrefix(srv.URL, "https://")
	for _, mode := range []string{"nethttp", "h1"} {
		var mu sync.Mutex
		var events []string
		add := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
		trace := &httptrace.ClientTrace{
			ConnectStart:      func(_, _ string) { add("connectStart") },
			ConnectDone:       func(_, _ string, _ error) { add("connectDone") },
			TLSHandshakeStart: func() { add("tlsStart") },
			TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
				add(map[bool]string{true: "tlsDone", false: "tlsFail"}[err == nil])
			},
			GotConn:              func(i httptrace.GotConnInfo) { add(map[bool]string{true: "reused", false: "new"}[i.Reused]) },
			WroteRequest:         func(httptrace.WroteRequestInfo) { add("wrote") },
			GotFirstResponseByte: func() { add("firstByte") },
		}
		fb := &http.Transport{IdleConnTimeout: 90 * time.Second, MaxIdleConnsPerHost: 4, DisableCompression: true,
			TLSClientConfig: trustServer(srv), ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second}
		var c *http.Client
		if mode == "h1" {
			tr := &h1Transport{pool: newH1Pool(fb, (&net.Dialer{Timeout: 5 * time.Second}).DialContext)}
			defer tr.pool.abort()
			tr.pool.probeTLS(context.Background(), []string{srv.URL})
			if tr.pool.https[addr] != h1HTTP1 {
				t.Fatalf("probe: %v", tr.pool.https)
			}
			c = &http.Client{Transport: tr}
		} else {
			c = &http.Client{Transport: fb}
		}
		ctx := httptrace.WithClientTrace(context.Background(), trace)
		for i := 0; i < 2; i++ {
			req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL, strings.NewReader("a=1"))
			resp, err := c.Do(req)
			if err != nil {
				t.Fatalf("%s: %v", mode, err)
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.TLS == nil || resp.Proto != "HTTP/1.1" {
				t.Errorf("%s: proto %s, tls %v", mode, resp.Proto, resp.TLS != nil)
			}
		}
		got := strings.Join(events, ",")
		want := "connectStart,connectDone,tlsStart,tlsDone,new,wrote,firstByte,reused,wrote,firstByte"
		if got != want {
			t.Errorf("%s: hooks %s, want %s", mode, got, want)
		}
	}
}

// A failed handshake (untrusted certificate) is reported the same way:
// TLSHandshakeDone with the error, and a request error naming the
// certificate.
func TestH1TLSHandshakeFailure(t *testing.T) {
	srv, _, _ := tlsServer(t, false, 0)
	addr := strings.TrimPrefix(srv.URL, "https://")
	fb := &http.Transport{TLSClientConfig: &tls.Config{}, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second}
	tr := &h1Transport{pool: newH1Pool(fb, (&net.Dialer{Timeout: 5 * time.Second}).DialContext)}
	defer tr.pool.abort()
	tr.pool.https[addr] = h1HTTP1 // as if probed: force the direct path
	var failed atomic.Bool
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) { failed.Store(err != nil) },
	})
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
	_, err := (&http.Client{Transport: tr}).Do(req)
	if err == nil || !strings.Contains(err.Error(), "certificate") || !failed.Load() {
		t.Fatalf("err %v, handshake failure traced %v", err, failed.Load())
	}
}
