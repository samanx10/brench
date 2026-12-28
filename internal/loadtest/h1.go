package loadtest

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// h1Transport is a sender's HTTP/1.1 client.
//
// Why it exists: net/http's Transport serves every request with three
// goroutines (the caller, the connection's writeLoop and its readLoop) and
// hands the request and the response between them over channels, plus a
// deadline context and timer per request for Client.Timeout. On a loopback
// benchmark that hand-off, not the HTTP work, is most of the load
// generator's CPU. A sender sends one request at a time and waits for it, so
// it can take an idle connection, write the request and read the response
// itself, on its own goroutine, with no hand-off.
//
// What is measured does not change: the sender still takes start before
// Client.Do and end after the body is read, the same httptrace hooks fire at
// the same points (GotConn, WroteRequest from Request.Write before the flush,
// GotFirstResponseByte after the first byte is peeked, DNS and connect from
// the dialer, TLSHandshakeStart/Done around the handshake between connect
// and GotConn), the same dialer is used (SSRF guard, dial pacing), the bytes
// on the wire are what net/http writes (Request.Write is the Transport's own
// writer), and connections are pooled the way net/http pools them: one
// shared idle pool per run, most recently used first, at most
// MaxIdleConnsPerHost idle per host, closed after IdleConnTimeout. So a
// constant-rate run with 1000 senders but 60 requests in flight still uses
// about 60 connections.
//
// https: the handshake uses the transport's own tls.Config (after net/http
// added its ALPN list, so the ClientHello offers h2 and http/1.1 exactly as
// before) with the same ServerName rule and handshake timeout. The protocol
// must not change, so an https host takes the direct path only once a probe
// handshake before the run (see probeTLS) showed that the server picks
// HTTP/1.1; a server that picks h2 stays on net/http, which speaks HTTP/2 to
// it as before. Hosts the probe did not see (templated URLs, redirects to
// other hosts) also stay on net/http.
//
// Retries follow net/http's rule (persistConn.shouldRetryRequest): only on a
// reused connection, once; a request is resent if none of it was written
// (nothingWrittenError), or if it is replayable (GET/HEAD/OPTIONS/TRACE or
// an Idempotency-Key, with a rewindable body) and no response byte arrived.
// A POST whose bytes may have reached the server is never resent. net/http
// also has a background reader that notices a server closing an idle
// connection before the connection is picked; for a request that is not
// replayable h1 makes the same check just before it reuses a connection
// (connGone: one poll of the socket), so a POST does not fail on a
// connection net/http would have dropped already.
//
// It hands to the shared net/http transport what it cannot serve exactly as
// net/http would: Expect: 100-continue, CONNECT, bodies that cannot be
// rewound or are over h1MaxBody (net/http writes them while it already
// reads the response), https Upgrade requests (net/http offers no ALPN for
// them) and https hosts that negotiate h2 or were not probed.
// BRENCH_HTTP_CLIENT=nethttp sends everything through net/http, for
// comparison and diagnosis.
//
// Like net/http it skips 1xx responses and limits response headers to 10 MB.
type h1Transport struct {
	pool *h1Pool
	// deadline bounds the whole request, redirects and body read included
	// (what Client.Timeout does); set by the sender before Client.Do.
	deadline time.Time
	// wire, when set, is what Request.Write produces for a request with URL
	// wireURL (a prepared request the sender copies): it is sent as is
	// instead of being formatted again. Redirect hops have other URLs.
	wire    []byte
	wireURL *url.URL
	// resent counts the times the current request was sent again after its
	// bytes had reached a reused connection that then failed with no
	// response byte (the replay rule below); the sender reads and resets
	// it per request (FinalResult.Resent).
	resent int
}

// h1Pool holds a run's direct-path connections.
type h1Pool struct {
	fallback    http.RoundTripper // the shared net/http transport
	dial        dialFunc
	idleTimeout time.Duration
	maxIdle     int // per host:port
	// tlsCfg is the transport's TLS config with net/http's ALPN list in it;
	// tlsTimeout its TLSHandshakeTimeout.
	tlsCfg     *tls.Config
	tlsTimeout time.Duration

	mu      sync.Mutex
	idle    map[string][]*h1Conn // by scheme://host:port, most recently used last
	open    map[*h1Conn]struct{} // every connection not yet closed
	aborted bool                 // the run context ended: no new connections
	// https holds, by host:port, what the server negotiated: h1HTTP1 lets
	// https requests take the direct path, h1HTTP2 (or no entry) keeps them
	// on net/http.
	https map[string]uint8
}

const (
	h1HTTP1 uint8 = 1
	h1HTTP2 uint8 = 2
)

// h1MaxBody is the largest request body sent on the direct path. h1 writes
// the whole request before it reads, while net/http reads the response as
// it writes: a server that answers early (413) and stops reading would
// otherwise behave differently for a body larger than the socket buffers.
const h1MaxBody = 64 << 10

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// h1MaxHeaderBytes is net/http's default limit on response headers.
const h1MaxHeaderBytes = 10 << 20

type h1Conn struct {
	key      string   // scheme://host:port
	conn     net.Conn // the TLS connection for https
	raw      net.Conn // the TCP connection
	tls      *tls.ConnectionState
	lr       limitReader // bounds header reads; br reads through it
	br       *bufio.Reader
	cw       countWriter // counts what reached conn; bw writes through it
	bw       *bufio.Writer
	used     bool // served a request already
	idleFrom time.Time
}

// countWriter counts the bytes the connection accepted, as net/http's
// persistConnWriter does to tell a nothingWrittenError.
type countWriter struct {
	w net.Conn
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// limitReader reads from r until n bytes are used up; n < 0 means no limit.
type limitReader struct {
	r io.Reader
	n int64
}

func (l *limitReader) Read(p []byte) (int, error) {
	if l.n == 0 {
		return 0, fmt.Errorf("net/http: server response headers exceeded %d bytes; aborted", h1MaxHeaderBytes)
	}
	if l.n > 0 && int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	if l.n > 0 {
		l.n -= int64(n)
	}
	return n, err
}

// useH1 turns the direct path off for tests that compare both clients.
var useH1 = true

// h1Enabled is false with useH1 off or BRENCH_HTTP_CLIENT=nethttp. The
// variable is read when each run starts, so a test (or a long-lived serve
// process's environment) can switch it between runs.
func h1Enabled() bool { return useH1 && os.Getenv("BRENCH_HTTP_CLIENT") != "nethttp" }

func newH1Pool(fallback *http.Transport, dial dialFunc) *h1Pool {
	// net/http adds its ALPN list (h2, http/1.1) to TLSClientConfig the
	// first time the transport is used; CloseIdleConnections does that too,
	// so the config read here is the one net/http handshakes with.
	fallback.CloseIdleConnections()
	cfg := fallback.TLSClientConfig
	if cfg == nil {
		cfg = &tls.Config{}
	}
	return &h1Pool{
		fallback:    fallback,
		dial:        dial,
		idleTimeout: fallback.IdleConnTimeout,
		maxIdle:     max(fallback.MaxIdleConnsPerHost, 1),
		tlsCfg:      cfg,
		tlsTimeout:  fallback.TLSHandshakeTimeout,
		idle:        make(map[string][]*h1Conn),
		open:        make(map[*h1Conn]struct{}),
		https:       make(map[string]uint8),
	}
}

// eligible reports whether req can take the direct path (see h1Transport
// for what stays on net/http).
func (p *h1Pool) eligible(req *http.Request) bool {
	if req.Method == http.MethodConnect {
		return false
	}
	switch req.URL.Scheme {
	case "http":
	case "https":
		if hasToken(req.Header, "Connection", "upgrade") {
			return false // net/http offers no ALPN (HTTP/1.1 only) for these
		}
		p.mu.Lock()
		proto := p.https[canonicalAddr(req)]
		p.mu.Unlock()
		if proto != h1HTTP1 {
			return false
		}
	default:
		return false
	}
	if _, ok := req.Header["Expect"]; ok {
		return false
	}
	if req.Body != nil && req.Body != http.NoBody {
		// A body of unknown length (ContentLength < 0) goes chunked, and
		// one of length 0 that is not NoBody is probed: Request.Write does
		// both, on either path.
		if req.GetBody == nil || req.ContentLength > h1MaxBody {
			return false
		}
	}
	return true
}

// replayable is net/http's Request.isReplayable: the request may be sent
// again after a connection failed, even if the server may have seen it.
func replayable(req *http.Request) bool {
	if req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
		return false
	}
	switch req.Method {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	}
	_, a := req.Header["Idempotency-Key"]
	_, b := req.Header["X-Idempotency-Key"]
	return a || b
}

func hasToken(h http.Header, key, token string) bool {
	for _, v := range h[key] {
		for _, tok := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), token) {
				return true
			}
		}
	}
	return false
}

// errH2 says that a connection to a host probed as HTTP/1.1 negotiated
// h2: the request goes to net/http, which speaks HTTP/2 to it.
var errH2 = errors.New("h1: server negotiated h2")

// RoundTrip implements http.RoundTripper.
func (t *h1Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.pool.eligible(req) {
		return t.roundTripFallback(req)
	}
	key, addr := connKey(req)
	replay := replayable(req)
	for attempt := 0; ; attempt++ {
		pc, err := t.getConn(req, key, addr, !replay)
		if err == errH2 {
			return t.roundTripFallback(req)
		}
		if err != nil {
			return nil, err
		}
		reused := pc.used
		written := pc.cw.n
		resp, gotByte, err := t.send(pc, req)
		if err == nil {
			return resp, nil
		}
		t.pool.closeConn(pc)
		// net/http's shouldRetryRequest: only a reused connection, and only
		// if nothing of the request reached it, or the request may be
		// replayed and no response byte arrived (the server closed the
		// connection while it sat idle). Once.
		retryable := pc.cw.n == written || replay && !gotByte
		if attempt > 0 || !reused || req.Context().Err() != nil || !retryable {
			return nil, err
		}
		if pc.cw.n != written {
			t.resent++ // the server may have seen it: the failure is hidden
		}
		if req.GetBody != nil && req.Body != nil && req.Body != http.NoBody {
			body, gerr := req.GetBody()
			if gerr != nil {
				return nil, err
			}
			r2 := *req
			r2.Body = body
			req = &r2
		}
	}
}

// send writes req on pc and reads the response head. gotByte reports
// whether any byte of a response arrived (then the request is not retried).
func (t *h1Transport) send(pc *h1Conn, req *http.Request) (resp *http.Response, gotByte bool, err error) {
	trace := httptrace.ContextClientTrace(req.Context())
	if !t.deadline.IsZero() {
		if err := pc.conn.SetDeadline(t.deadline); err != nil {
			return nil, false, err
		}
	}
	pc.used = true
	// Request.Write fires WroteRequest itself, before the flush, exactly
	// where it fires under net/http's writeLoop (which also flushes after).
	if t.wire != nil && req.URL == t.wireURL {
		_, err = pc.bw.Write(t.wire)
		if req.Body != nil {
			req.Body.Close() // Request.Write closes it too
		}
		if trace != nil && trace.WroteRequest != nil {
			trace.WroteRequest(httptrace.WroteRequestInfo{Err: err})
		}
	} else {
		err = req.Write(pc.bw)
	}
	if err == nil {
		err = pc.bw.Flush()
	}
	if err != nil {
		return nil, false, err
	}
	pc.lr.n = h1MaxHeaderBytes
	if _, err := pc.br.Peek(1); err != nil {
		return nil, false, err
	}
	if trace != nil && trace.GotFirstResponseByte != nil {
		trace.GotFirstResponseByte()
	}
	for {
		resp, err = http.ReadResponse(pc.br, req)
		if err != nil {
			return nil, true, err
		}
		// 1xx are interim (101 ends the exchange, as in net/http).
		if resp.StatusCode < 100 || resp.StatusCode > 199 || resp.StatusCode == http.StatusSwitchingProtocols {
			break
		}
	}
	pc.lr.n = -1
	resp.TLS = pc.tls
	keep := !resp.Close && !req.Close && resp.StatusCode != http.StatusSwitchingProtocols && !wantsClose(req.Header)
	if resp.Body == http.NoBody {
		if keep {
			t.pool.put(pc)
		} else {
			t.pool.closeConn(pc)
		}
		return resp, true, nil
	}
	resp.Body = &h1Body{rc: resp.Body, t: t, pc: pc, keep: keep}
	return resp, true, nil
}

func wantsClose(h http.Header) bool { return hasToken(h, "Connection", "close") }

// h1Body hands the connection back once the body was read to its end, and
// closes it otherwise (an unread remainder cannot be skipped cheaply, and
// draining it could read far past the response size limit).
type h1Body struct {
	rc     io.ReadCloser
	t      *h1Transport
	pc     *h1Conn
	keep   bool
	eof    bool
	closed bool
}

func (b *h1Body) Read(p []byte) (int, error) {
	if b.closed {
		return 0, errors.New("http: read on closed response body")
	}
	n, err := b.rc.Read(p)
	if err == io.EOF {
		b.eof = true
	}
	return n, err
}

func (b *h1Body) Close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	if b.eof && b.keep {
		_ = b.rc.Close() // at EOF: nothing left to drain
		b.t.pool.put(b.pc)
		return nil
	}
	b.t.pool.closeConn(b.pc)
	return nil
}

// getConn takes the most recently used idle connection for key, or dials
// addr. A connection with unread bytes is dropped; check (for a request
// that must not be resent) also drops idle connections the server already
// closed, which net/http's background reader would have dropped before the
// request picked one.
func (t *h1Transport) getConn(req *http.Request, key, addr string, check bool) (*h1Conn, error) {
	ctx := req.Context()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := t.pool
	trace := httptrace.ContextClientTrace(ctx)
	for {
		pc := p.take(key)
		if pc == nil {
			break
		}
		// Bytes buffered on an idle connection are no reply to anything
		// (a server that wrote past its Content-Length): net/http's reader
		// drops such a connection, so h1 does too, for every method; the
		// poll for a closed socket costs a syscall, so only requests that
		// must not be resent pay it.
		if pc.br.Buffered() > 0 || (check && connGone(pc.raw)) {
			p.closeConn(pc)
			continue
		}
		if trace != nil && trace.GotConn != nil {
			trace.GotConn(httptrace.GotConnInfo{Conn: pc.conn, Reused: true, WasIdle: true, IdleTime: time.Since(pc.idleFrom)})
		}
		return pc, nil
	}
	dctx := ctx
	if !t.deadline.IsZero() {
		var cancel context.CancelFunc
		dctx, cancel = context.WithDeadline(ctx, t.deadline)
		defer cancel()
	}
	raw, err := p.dial(dctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	// The dial record (recordDials) is handed to GotConn below and released
	// there or on failure; requests read and write the connection under it,
	// so a reused connection costs no extra call per read and write.
	var dc *dialedConn
	if d, ok := raw.(*dialedConn); ok {
		dc, raw = d, d.Conn
	}
	fail := func(err error) (*h1Conn, error) {
		if dc != nil {
			dc.rec.release()
		}
		return nil, err
	}
	pc := &h1Conn{key: key, conn: raw, raw: raw}
	if req.URL.Scheme == "https" {
		tc, err := tlsHandshake(dctx, raw, p.tlsCfg, p.tlsTimeout, req.URL.Hostname(), trace)
		if err != nil {
			return fail(err)
		}
		cs := tc.ConnectionState()
		if cs.NegotiatedProtocol == "h2" {
			// The server changed its mind since the probe: keep this host
			// on net/http from now on, and do not speak HTTP/1.1 on an h2
			// connection.
			tc.Close()
			p.mu.Lock()
			p.https[addr] = h1HTTP2
			p.mu.Unlock()
			return fail(errH2)
		}
		pc.conn, pc.tls = tc, &cs
	}
	pc.lr = limitReader{r: pc.conn, n: -1}
	pc.br = bufio.NewReaderSize(&pc.lr, 4096)
	pc.cw = countWriter{w: pc.conn}
	pc.bw = bufio.NewWriterSize(&pc.cw, 4096)
	p.mu.Lock()
	if p.aborted {
		p.mu.Unlock()
		pc.conn.Close()
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		return fail(context.Canceled)
	}
	p.open[pc] = struct{}{}
	p.mu.Unlock()
	if trace != nil && trace.GotConn != nil {
		c := pc.conn
		if dc != nil {
			c = dc // carries the dial record
		}
		trace.GotConn(httptrace.GotConnInfo{Conn: c})
	}
	if dc != nil {
		dc.rec.release() // no-op once GotConn took it; a request without a trace
	}
	return pc, nil
}

// tlsHandshake is net/http's persistConn.addTLS: the transport's config with
// ServerName set to the URL's host when it is empty, TLSHandshakeStart
// before and TLSHandshakeDone after, bounded by TLSHandshakeTimeout. On
// failure the TCP connection is closed.
func tlsHandshake(ctx context.Context, raw net.Conn, cfg *tls.Config, timeout time.Duration, host string, trace *httptrace.ClientTrace) (*tls.Conn, error) {
	cfg = cfg.Clone()
	if cfg.ServerName == "" {
		cfg.ServerName = host
	}
	tc := tls.Client(raw, cfg)
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, timeout, errTLSHandshakeTimeout)
		defer cancel()
	}
	if trace != nil && trace.TLSHandshakeStart != nil {
		trace.TLSHandshakeStart()
	}
	err := tc.HandshakeContext(ctx)
	if err != nil {
		if context.Cause(ctx) == errTLSHandshakeTimeout {
			err = errTLSHandshakeTimeout
		}
		raw.Close()
		if trace != nil && trace.TLSHandshakeDone != nil {
			trace.TLSHandshakeDone(tls.ConnectionState{}, err)
		}
		return nil, err
	}
	if trace != nil && trace.TLSHandshakeDone != nil {
		trace.TLSHandshakeDone(tc.ConnectionState(), nil)
	}
	return tc, nil
}

// errTLSHandshakeTimeout is net/http's tlsHandshakeTimeoutError.
var errTLSHandshakeTimeout error = tlsTimeoutError{}

type tlsTimeoutError struct{}

func (tlsTimeoutError) Timeout() bool   { return true }
func (tlsTimeoutError) Temporary() bool { return true }
func (tlsTimeoutError) Error() string   { return "net/http: TLS handshake timeout" }

// probeTLS learns, before the run, which protocol each https host in urls
// negotiates: one handshake per host with the same config and ALPN offer as
// net/http's, on the run's dialer, then the connection is closed (no session
// is cached from it, so the first measured handshake is a full one, as
// before). An h2 host, a host the probe could not reach and a host it did
// not see stay on net/http.
func (p *h1Pool) probeTLS(ctx context.Context, urls []string) {
	hosts := map[string]string{} // addr -> host name
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			continue
		}
		hosts[canonicalAddr(&http.Request{URL: u})] = u.Hostname()
	}
	if len(hosts) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for addr, host := range hosts {
		wg.Go(func() {
			raw, err := p.dial(ctx, "tcp", addr)
			if err != nil {
				return
			}
			cfg := p.tlsCfg.Clone()
			cfg.ClientSessionCache = nil
			tc, err := tlsHandshake(ctx, raw, cfg, p.tlsTimeout, host, nil)
			if err != nil {
				return
			}
			proto := h1HTTP1
			if tc.ConnectionState().NegotiatedProtocol == "h2" {
				proto = h1HTTP2
			}
			tc.Close()
			p.mu.Lock()
			p.https[addr] = proto
			p.mu.Unlock()
		})
	}
	wg.Wait()
}

// take pops the most recently used idle connection for key that has not
// been idle for longer than the idle timeout; nil when there is none.
func (p *h1Pool) take(key string) *h1Conn {
	var stale []*h1Conn
	p.mu.Lock()
	var pc *h1Conn
	list := p.idle[key]
	for len(list) > 0 {
		c := list[len(list)-1]
		list[len(list)-1] = nil
		list = list[:len(list)-1]
		if p.idleTimeout > 0 && time.Since(c.idleFrom) > p.idleTimeout {
			delete(p.open, c)
			stale = append(stale, c)
			continue
		}
		pc = c
		break
	}
	p.idle[key] = list
	p.mu.Unlock()
	for _, c := range stale {
		c.conn.Close()
	}
	return pc
}

// put returns a connection whose response was read to its end.
func (p *h1Pool) put(pc *h1Conn) {
	pc.idleFrom = time.Now()
	p.mu.Lock()
	if _, ok := p.open[pc]; ok && !p.aborted && len(p.idle[pc.key]) < p.maxIdle {
		p.idle[pc.key] = append(p.idle[pc.key], pc)
		p.mu.Unlock()
		return
	}
	delete(p.open, pc)
	p.mu.Unlock()
	pc.conn.Close()
}

func (p *h1Pool) closeConn(pc *h1Conn) {
	p.mu.Lock()
	delete(p.open, pc)
	p.mu.Unlock()
	pc.conn.Close()
}

// abort closes every connection, idle or in use, failing requests in flight
// at once, and refuses new ones. It runs when the run context ends (Stop,
// drain cut) and at the end of the run.
func (p *h1Pool) abort() {
	p.mu.Lock()
	p.aborted = true
	open := p.open
	p.open = make(map[*h1Conn]struct{})
	p.idle = make(map[string][]*h1Conn)
	p.mu.Unlock()
	for c := range open {
		c.conn.Close()
	}
}

// roundTripFallback sends req through net/http with the request deadline on
// its context, which is what Client.Timeout would have done.
func (t *h1Transport) roundTripFallback(req *http.Request) (*http.Response, error) {
	if t.deadline.IsZero() {
		return t.pool.fallback.RoundTrip(req)
	}
	ctx, cancel := context.WithDeadline(req.Context(), t.deadline)
	resp, err := t.pool.fallback.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// canonicalAddr is host:port for the URL (port 80 or 443 by default).
func canonicalAddr(req *http.Request) string {
	host, port := req.URL.Hostname(), req.URL.Port()
	if port == "" {
		port = "80"
		if req.URL.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(host, port)
}

// connKey is the pool key (scheme://host:port, as net/http keys its pool)
// and the address to dial.
func connKey(req *http.Request) (key, addr string) {
	addr = canonicalAddr(req)
	return req.URL.Scheme + "://" + addr, addr
}
