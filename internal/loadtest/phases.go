package loadtest

import (
	"crypto/tls"
	"net/http/httptrace"
	"sync/atomic"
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

// tracer collects httptrace events for one sender. It is built once per
// sender, with its ClientTrace attached to the sender's context once, so
// tracing adds no allocation per request.
//
// net/http may call trace hooks from other goroutines, and a dial started
// for one request can finish after that request got another connection.
// Timestamps are therefore atomics, reset at the start of every request, and
// the dial phases are captured at GotConn: a new connection's DNS, connect and
// TLS events have all happened by then, and anything that fires later
// belongs to some other dial.
type tracer struct {
	t0 time.Time // monotonic origin for the int64 timestamps

	dnsStart, dnsDone   atomic.Int64
	connStart, connDone atomic.Int64
	tlsStart, tlsDone   atomic.Int64
	wrote, firstByte    atomic.Int64

	conn                 atomic.Int32 // connNone, connNew or connReused
	dialDNS, dialConnect atomic.Int64 // captured at GotConn for a new connection, -1 = not paid
	dialTLS              atomic.Int64

	trace *httptrace.ClientTrace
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
		TLSHandshakeStart: func() { t.mark(&t.tlsStart) },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil {
				t.mark(&t.tlsDone)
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

func (t *tracer) gotConn(info httptrace.GotConnInfo) {
	if info.Reused {
		t.conn.Store(connReused)
		return
	}
	t.dialDNS.Store(span(t.dnsStart.Load(), t.dnsDone.Load()))
	t.dialConnect.Store(span(t.connStart.Load(), t.connDone.Load()))
	t.dialTLS.Store(span(t.tlsStart.Load(), t.tlsDone.Load()))
	t.conn.Store(connNew)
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
	}
}
