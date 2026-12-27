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
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// gatedDial holds the dial numbered hold (1-based) until release is closed,
// after telling entered; every other dial goes straight through.
type gatedDial struct {
	n       atomic.Int32
	hold    int32
	entered chan struct{}
	release chan struct{}
}

func (g *gatedDial) wrap(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if g.n.Add(1) == g.hold {
			close(g.entered)
			<-g.release
		}
		return dial(ctx, network, addr)
	}
}

// dialRecHarness is the engine's request path without the engine: senders
// with their tracers, the run's net/http client with recordDials outermost,
// and one phase accumulator.
type dialRecHarness struct {
	t      *testing.T
	e      *Engine
	client *http.Client
	acc    phaseAcc
	url    string
}

func newDialRecHarness(t *testing.T, srv *httptest.Server, gate *gatedDial) *dialRecHarness {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	cfg := models.TestConfig{URL: srv.URL, TimeoutSeconds: 10}
	client := newHTTPClient(cfg, testLimits(), 4, &tls.Config{RootCAs: pool}, -1)
	tr := client.Transport.(*http.Transport)
	tr.DialContext = recordDials(gate.wrap(tr.DialContext))
	t.Cleanup(tr.CloseIdleConnections)
	p, err := newPlan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &dialRecHarness{t: t, e: &Engine{ctx: context.Background(), plan: p}, client: client, url: srv.URL}
}

func (h *dialRecHarness) sender() *sender {
	s := &sender{e: h.e}
	s.tr = newSenderTracer(h.e.ctx)
	s.tracers = []*tracer{s.tr}
	s.ctx = s.tr.ctx
	return s
}

// inflight is a request whose response head arrived and whose body is not
// read yet: its connection stays busy until done.
type inflight struct {
	h    *dialRecHarness
	tr   *tracer
	resp *http.Response
	p    phaseTimes
}

func (h *dialRecHarness) start(s *sender) *inflight {
	h.t.Helper()
	s.pickTracer()
	s.tr.reset()
	req, err := http.NewRequestWithContext(s.reqCtx(), http.MethodGet, h.url, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	return &inflight{h: h, tr: s.tr, resp: resp}
}

// done reads the body to its end (the connection goes back to the pool),
// takes the request's phases and records them.
func (r *inflight) done() phaseTimes {
	if _, err := io.Copy(io.Discard, r.resp.Body); err != nil {
		r.h.t.Fatal(err)
	}
	r.resp.Body.Close()
	r.tr.result(time.Now(), &r.p)
	r.h.acc.record(&r.p)
	return r.p
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func noDialPhases(p phaseTimes) bool {
	return p.d[phaseDNS] < 0 && p.d[phaseConnect] < 0 && p.d[phaseTLS] < 0
}

// A dial net/http abandons (its request got a connection another request
// freed first) finishes in the background and pools its connection. Its
// DNS, connect and TLS belong to that connection: they reach the first
// request that uses it, even one from another tracer, never the request
// that happened to be in flight when the dial's events fired, and the
// connection counts as new exactly once. Ordering is forced with a gated
// dialer and the pool's own hand-offs; nothing depends on timing.
func TestAbandonedDialPhasesFollowTheConnection(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	gate := &gatedDial{hold: 2, entered: make(chan struct{}), release: make(chan struct{})}
	h := newDialRecHarness(t, srv, gate)
	x, y := h.sender(), h.sender()

	// R1 (x) dials C1 and keeps it busy.
	r1 := h.start(x)
	// R2 (y) finds no idle connection and dials (dial 2, held).
	r2c := make(chan *inflight, 1)
	go func() { r2c <- h.start(y) }()
	<-gate.entered
	// C1 comes free: net/http gives it to R2, whose dial goes on alone.
	p1 := r1.done()
	r2 := <-r2c
	p2 := r2.done()
	y0 := y.tr
	if got := y0.pending.Load(); got != 1 {
		t.Fatalf("y's first tracer: %d dials pending, want 1 (the abandoned dial)", got)
	}

	// R3 (y) is sent under another tracer while that dial is pending, and
	// the dial finishes (connect, TLS) while R3 is in flight.
	r3 := h.start(y)
	if r3.tr == y0 {
		t.Fatal("R3 was sent under the tracer whose dial is still pending")
	}
	close(gate.release)
	waitFor(t, "the abandoned dial's TLS handshake", func() bool {
		r := y0.last.Load()
		return r != nil && r.tlsDone.Load() != 0
	})
	p3 := r3.done()

	// The pool holds C1 and C2 (fresh, from the abandoned dial). R4 (x)
	// and R5 (y) take one each, both held at once; which gets which
	// depends on when net/http pooled C2, so the checks do not care.
	r4 := h.start(x)
	r5 := h.start(y)
	p4, p5 := r4.done(), r5.done()
	if p4.conn == connNew {
		p4, p5 = p5, p4
	}

	for i, p := range []phaseTimes{p2, p3, p4} {
		if p.conn != connReused || !noDialPhases(p) {
			t.Errorf("R%d (reused C1): %+v", i+2, p)
		}
	}
	if p1.conn != connNew || p1.d[phaseConnect] < 0 || p1.d[phaseTLS] < 0 {
		t.Errorf("R1 (dialled C1): %+v", p1)
	}
	if p5.conn != connNew || p5.d[phaseConnect] < 0 || p5.d[phaseTLS] < 0 {
		t.Errorf("first request on the abandoned dial's C2 has no dial phases: %+v", p5)
	}
	if p5.d[phaseDNS] >= 0 {
		t.Errorf("C2: a DNS time for a literal IP: %v", p5.d[phaseDNS])
	}
	if h.acc.newConns != 2 || h.acc.reusedConns != 3 {
		t.Errorf("connections: %d new, %d reused; want 2 and 3", h.acc.newConns, h.acc.reusedConns)
	}
	if n := h.acc.h[phaseConnect].Count(); n != 2 {
		t.Errorf("%d connect samples, want 2 (one per connection)", n)
	}
	if n := h.acc.h[phaseTLS].Count(); n != 2 {
		t.Errorf("%d TLS samples, want 2", n)
	}
	for _, s := range []*sender{x, y} {
		for _, tr := range s.tracers {
			if n := tr.pending.Load(); n != 0 {
				t.Errorf("a tracer still has %d dials pending", n)
			}
		}
	}
}

// A dial that fails, or whose connection is closed before any request got
// it, ends its pending state, so the tracer is free again.
func TestDialRecReleasedOnFailureAndClose(t *testing.T) {
	tr := newSenderTracer(context.Background())
	fail := recordDials(func(context.Context, string, string) (net.Conn, error) { return nil, errPrivateAddress })
	if _, err := fail(tr.ctx, "tcp", "x:1"); err == nil {
		t.Fatal("want the dial error")
	}
	if n := tr.pending.Load(); n != 0 {
		t.Fatalf("after a failed dial: %d pending", n)
	}
	a, b := net.Pipe()
	defer b.Close()
	ok := recordDials(func(context.Context, string, string) (net.Conn, error) { return a, nil })
	c, err := ok(tr.ctx, "tcp", "x:1")
	if err != nil {
		t.Fatal(err)
	}
	if n := tr.pending.Load(); n != 1 {
		t.Fatalf("while the connection is unused: %d pending, want 1", n)
	}
	c.Close()
	c.Close()
	if n := tr.pending.Load(); n != 0 {
		t.Fatalf("after close: %d pending", n)
	}
}

// Two dials pending under one tracer (a sender past maxTracers, or a
// redirect while an earlier dial runs): TLS events name no connection, so
// neither dial reports a TLS time; DNS and connect come from each dial's
// own trace and stay. The tracer is clean again once both are done.
func TestTwoPendingDialsReportNoTLS(t *testing.T) {
	tr := newSenderTracer(context.Background())
	h := httptrace.ContextClientTrace(tr.ctx)
	var conns []net.Conn
	dial := recordDials(func(ctx context.Context, _, _ string) (net.Conn, error) {
		dt := httptrace.ContextClientTrace(ctx)
		dt.ConnectStart("tcp", "x")
		dt.ConnectDone("tcp", "x", nil)
		a, b := net.Pipe()
		conns = append(conns, b)
		return a, nil
	})
	c1, _ := dial(tr.ctx, "tcp", "x:1")
	c2, _ := dial(tr.ctx, "tcp", "x:1")
	h.TLSHandshakeStart()
	h.TLSHandshakeDone(tls.ConnectionState{}, nil)
	var p phaseTimes
	for _, c := range []net.Conn{c1, c2} {
		tr.reset()
		h.GotConn(httptrace.GotConnInfo{Conn: c})
		tr.result(time.Now(), &p)
		if p.conn != connNew || p.d[phaseConnect] < 0 || p.d[phaseTLS] >= 0 {
			t.Errorf("%+v: want new, a connect time and no TLS time", p)
		}
	}
	if tr.pending.Load() != 0 || tr.mixed.Load() {
		t.Errorf("pending %d mixed %v after both were used", tr.pending.Load(), tr.mixed.Load())
	}
	// A later single dial under the same tracer reports its TLS again.
	c3, _ := dial(tr.ctx, "tcp", "x:1")
	tr.reset()
	h.TLSHandshakeStart()
	h.TLSHandshakeDone(tls.ConnectionState{}, nil)
	h.GotConn(httptrace.GotConnInfo{Conn: c3})
	tr.result(time.Now(), &p)
	if p.d[phaseTLS] < 0 {
		t.Errorf("single dial after the mix: %+v, want a TLS time", p)
	}
	// A second GotConn for the same new connection (another h2 stream)
	// counts as a reuse, not a second new connection.
	tr.reset()
	h.GotConn(httptrace.GotConnInfo{Conn: c3})
	tr.result(time.Now(), &p)
	if p.conn != connReused || !noDialPhases(p) {
		t.Errorf("second GotConn on one connection: %+v", p)
	}
	for _, c := range append(conns, c1, c2, c3) {
		c.Close()
	}
}

// h1 dials through the same recorder: the first request on a connection
// takes its dial phases and counts it as new, later ones reuse it.
func TestH1TakesDialPhasesFromTheConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, TimeoutSeconds: 10}
	client := newHTTPClient(cfg, testLimits(), 1, nil, -1)
	tr := client.Transport.(*http.Transport)
	tr.DialContext = recordDials(tr.DialContext)
	pool := newH1Pool(tr, tr.DialContext)
	defer pool.abort()
	c := &http.Client{Transport: &h1Transport{pool: pool}}
	t1 := newSenderTracer(context.Background())
	var acc phaseAcc
	for i := range 3 {
		t1.reset()
		req, _ := http.NewRequestWithContext(t1.ctx, http.MethodGet, srv.URL, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		var p phaseTimes
		t1.result(time.Now(), &p)
		acc.record(&p)
		if i == 0 && (p.conn != connNew || p.d[phaseConnect] < 0) {
			t.Fatalf("first h1 request: %+v", p)
		}
		if i > 0 && (p.conn != connReused || !noDialPhases(p)) {
			t.Fatalf("h1 request %d: %+v", i+1, p)
		}
	}
	if acc.newConns != 1 || acc.reusedConns != 2 || t1.pending.Load() != 0 {
		t.Fatalf("new %d reused %d pending %d", acc.newConns, acc.reusedConns, t1.pending.Load())
	}
}
