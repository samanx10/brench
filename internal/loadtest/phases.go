package loadtest

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http/httptrace"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
)

// Request phases, measured with net/http/httptrace.
const (
	phaseDNS = iota
	phaseConnect
	phaseTLS
	phaseTTFB     // request fully written -> first response byte
	phaseTransfer // first response byte -> body fully read
	numPhases
)

// phaseTimes is what one request paid per phase; a negative value means the
// phase did not happen for this request (DNS, connect and TLS are skipped on
// a reused connection, TLS on plain HTTP).
type phaseTimes struct {
	conn int8 // connNone, connNew or connReused
	d    [numPhases]time.Duration
}

const (
	connNone   = 0 // no connection obtained (dial failed)
	connNew    = 1
	connReused = 2
)

// tracer collects httptrace events for the request a sender has in flight.
// It is built once, with its ClientTrace attached to its own context once,
// so tracing adds no allocation per request. A sender has one tracer, plus
// more only while a dial started under the first one is still pending (see
// dialRec and sender.pickTracer).
//
// Dial phases come from the dialRec of the connection the request got (a
// dial's DNS, connect and TLS belong to the connection it produced, and
// reach a request only through that connection): see gotConn. The
// tracer's own DNS, connect and TLS marks are the fallback for a
// connection brench did not dial through recordDials. net/http may call
// trace hooks from other goroutines, so timestamps are atomics, reset at
// the start of every request.
type tracer struct {
	t0 time.Time // monotonic origin for the int64 timestamps

	dnsStart, dnsDone   atomic.Int64
	connStart, connDone atomic.Int64
	tlsStart, tlsDone   atomic.Int64
	wrote, firstByte    atomic.Int64

	conn                 atomic.Int32 // connNone, connNew or connReused
	dialDNS, dialConnect atomic.Int64 // captured at GotConn for a new connection, -1 = not paid
	dialTLS              atomic.Int64

	// pending counts dials started under this tracer's context that have
	// not given their connection to a request yet (or failed, or closed).
	// A sender sends a request under this tracer only while it is 0, so
	// the TLS hooks, which name no connection, belong to the one dial in
	// last. mixed is set while more than one dial is pending.
	pending atomic.Int32
	mixed   atomic.Bool
	last    atomic.Pointer[dialRec]

	trace *httptrace.ClientTrace
	ctx   context.Context // the sender's context with trace attached (nil in unit tests)
}

// tracerKey carries the tracer a request was sent under, so recordDials
// can count the dial against it.
type tracerKey struct{}

// newSenderTracer returns a tracer whose context is base with the trace
// and the tracer itself attached.
func newSenderTracer(base context.Context) *tracer {
	t := newTracer()
	t.ctx = context.WithValue(httptrace.WithClientTrace(base, t.trace), tracerKey{}, t)
	return t
}

func newTracer() *tracer {
	t := &tracer{t0: clock.Now()}
	t.trace = &httptrace.ClientTrace{
		DNSStart:     func(httptrace.DNSStartInfo) { t.mark(&t.dnsStart) },
		DNSDone:      func(httptrace.DNSDoneInfo) { t.mark(&t.dnsDone) },
		ConnectStart: func(_, _ string) { t.connStart.CompareAndSwap(0, t.now()) }, // first attempt (happy eyeballs)
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				t.mark(&t.connDone)
			}
		},
		TLSHandshakeStart: func() {
			t.mark(&t.tlsStart)
			if r := t.last.Load(); r != nil {
				r.mark(&r.tlsStart)
			}
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil {
				t.mark(&t.tlsDone)
				if r := t.last.Load(); r != nil {
					r.mark(&r.tlsDone)
				}
			}
		},
		GotConn:              t.gotConn,
		WroteRequest:         func(httptrace.WroteRequestInfo) { t.mark(&t.wrote) },
		GotFirstResponseByte: func() { t.mark(&t.firstByte) },
	}
	return t
}

// now is nanoseconds since t0 on the monotonic clock, never 0 for an event.
func (t *tracer) now() int64 { return int64(clock.Since(t.t0)) + 1 }

func (t *tracer) mark(v *atomic.Int64) { v.Store(t.now()) }

func (t *tracer) reset() {
	t.dnsStart.Store(0)
	t.dnsDone.Store(0)
	t.connStart.Store(0)
	t.connDone.Store(0)
	t.tlsStart.Store(0)
	t.tlsDone.Store(0)
	t.wrote.Store(0)
	t.firstByte.Store(0)
	t.conn.Store(connNone)
	t.dialDNS.Store(-1)
	t.dialConnect.Store(-1)
	t.dialTLS.Store(-1)
}

// gotConn records which connection the request got. A connection that
// came from recordDials counts as new for the first request that gets it,
// whichever request started the dial, and that request takes the dial's
// phases; every later request on it counts as a reuse. net/http's own
// Reused flag is not used for these: it reports true for a connection an
// abandoned dial pooled before any request ran on it, which would count
// that connection as never opened and drop its dial phases.
func (t *tracer) gotConn(info httptrace.GotConnInfo) {
	if r := dialRecOf(info.Conn); r != nil {
		if r.done.Load() || !r.release() {
			t.conn.Store(connReused) // also a second h2 stream racing to a new connection
			return
		}
		t.dialDNS.Store(span(r.dnsStart.Load(), r.dnsDone.Load()))
		t.dialConnect.Store(span(r.connStart.Load(), r.connDone.Load()))
		t.dialTLS.Store(-1)
		if !r.tlsMixed.Load() {
			t.dialTLS.Store(span(r.tlsStart.Load(), r.tlsDone.Load()))
		}
		t.conn.Store(connNew)
		return
	}
	if info.Reused {
		t.conn.Store(connReused)
		return
	}
	t.dialDNS.Store(span(t.dnsStart.Load(), t.dnsDone.Load()))
	t.dialConnect.Store(span(t.connStart.Load(), t.connDone.Load()))
	t.dialTLS.Store(span(t.tlsStart.Load(), t.tlsDone.Load()))
	t.conn.Store(connNew)
}

// dialStarted and dialEnded keep pending, mixed and last (see tracer).
func (t *tracer) dialStarted(r *dialRec) {
	if t.pending.Add(1) > 1 {
		// Two dials under one tracer: TLS events cannot be told apart, so
		// neither dial reports a TLS time (DNS and connect still do: they
		// come from each dial's own trace).
		t.mixed.Store(true)
		if p := t.last.Load(); p != nil {
			p.tlsMixed.Store(true)
		}
		r.tlsMixed.Store(true)
	}
	t.last.Store(r)
}

func (t *tracer) dialEnded(r *dialRec) {
	t.last.CompareAndSwap(r, nil)
	if t.pending.Add(-1) == 0 {
		t.mixed.Store(false)
	}
}

// dialRec is one dial's phases: DNS and connect from a trace attached to
// that dial alone, TLS from the hooks of the tracer the dial was started
// under (see tracer.pending). It travels with the connection (dialedConn)
// and reaches the first request that gets the connection, which may not
// be the request that started the dial: net/http gives a waiting request
// whichever connection is ready first and pools the other.
type dialRec struct {
	t0     time.Time
	tracer *tracer // nil: no sender (the TLS probe)

	dnsStart, dnsDone   atomic.Int64
	connStart, connDone atomic.Int64
	tlsStart, tlsDone   atomic.Int64
	tlsMixed            atomic.Bool
	done                atomic.Bool // given to a request, failed or closed
}

func (r *dialRec) now() int64 { return int64(clock.Since(r.t0)) + 1 }

func (r *dialRec) mark(v *atomic.Int64) { v.Store(r.now()) }

// release ends the dial's pending state once; true the first time.
func (r *dialRec) release() bool {
	if !r.done.CompareAndSwap(false, true) {
		return false
	}
	if r.tracer != nil {
		r.tracer.dialEnded(r)
	}
	return true
}

func (r *dialRec) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { r.mark(&r.dnsStart) },
		DNSDone:  func(httptrace.DNSDoneInfo) { r.mark(&r.dnsDone) },
		ConnectStart: func(_, _ string) {
			r.connStart.CompareAndSwap(0, r.now()) // first attempt (happy eyeballs)
		},
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				r.mark(&r.connDone)
			}
		},
	}
}

// recordDials wraps a dial so that every connection carries its own
// dialRec (see dialedConn). The run's net/http transport and h1 both dial
// through it.
func recordDials(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		r := &dialRec{t0: clock.Now()}
		if t, _ := ctx.Value(tracerKey{}).(*tracer); t != nil {
			r.tracer = t
			t.dialStarted(r)
		}
		c, err := dial(httptrace.WithClientTrace(ctx, r.trace()), network, addr)
		if err != nil {
			r.release()
			return nil, err
		}
		return &dialedConn{Conn: c, rec: r}, nil
	}
}

// dialedConn is a connection from recordDials. Closing it ends its dial's
// pending state if no request got it.
type dialedConn struct {
	net.Conn
	rec *dialRec
}

func (c *dialedConn) Close() error {
	c.rec.release()
	return c.Conn.Close()
}

// SyscallConn reaches the socket (h1's connGone polls it).
func (c *dialedConn) SyscallConn() (syscall.RawConn, error) {
	if sc, ok := c.Conn.(syscall.Conn); ok {
		return sc.SyscallConn()
	}
	return nil, errNoSyscallConn
}

var errNoSyscallConn = errors.New("connection has no socket")

// dialRecOf finds the dialRec under a connection net/http or h1 reports in
// GotConn: a dialedConn, possibly inside TLS (twice for https through an
// https proxy).
func dialRecOf(c net.Conn) *dialRec {
	for range 3 {
		switch v := c.(type) {
		case *dialedConn:
			return v.rec
		case *tls.Conn:
			c = v.NetConn()
		default:
			return nil
		}
	}
	return nil
}

func span(start, end int64) int64 {
	if start == 0 || end == 0 || end < start {
		return -1
	}
	return end - start
}

// result reads the phases of the request that just finished at end.
func (t *tracer) result(end time.Time, out *phaseTimes) {
	out.conn = int8(t.conn.Load())
	out.d[phaseDNS] = time.Duration(t.dialDNS.Load())
	out.d[phaseConnect] = time.Duration(t.dialConnect.Load())
	out.d[phaseTLS] = time.Duration(t.dialTLS.Load())
	wrote, first := t.wrote.Load(), t.firstByte.Load()
	out.d[phaseTTFB] = time.Duration(span(wrote, first))
	out.d[phaseTransfer] = -1
	if first != 0 {
		out.d[phaseTransfer] = time.Duration(span(first, int64(end.Sub(t.t0))+1))
	}
}

// phaseAcc accumulates phases in a shard.
type phaseAcc struct {
	h                     [numPhases]Histogram
	newConns, reusedConns int64
	tail                  tailAcc // where the slowest requests' time went (tailcause.go)
}

func (a *phaseAcc) record(p *phaseTimes) {
	switch p.conn {
	case connNew:
		a.newConns++
	case connReused:
		a.reusedConns++
	}
	for i, d := range p.d {
		if d >= 0 {
			a.h[i].Record(d)
		}
	}
}

func (a *phaseAcc) merge(o *phaseAcc) {
	for i := range a.h {
		a.h[i].Merge(&o.h[i])
	}
	a.newConns += o.newConns
	a.reusedConns += o.reusedConns
	a.tail.merge(&o.tail)
}

// stats returns nil when no request got as far as a connection.
func (a *phaseAcc) stats() *models.PhaseStats {
	conns := a.newConns + a.reusedConns
	if conns == 0 {
		return nil
	}
	return &models.PhaseStats{
		DNS:          a.h[phaseDNS].Stats(),
		Connect:      a.h[phaseConnect].Stats(),
		TLS:          a.h[phaseTLS].Stats(),
		TTFB:         a.h[phaseTTFB].Stats(),
		Transfer:     a.h[phaseTransfer].Stats(),
		ConnReusePct: roundTo(float64(a.reusedConns)/float64(conns)*100, 2),
		NewConns:     a.newConns,
		Tail:         a.tail.cause(),
	}
}
