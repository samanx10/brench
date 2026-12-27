package loadtest

import (
	"crypto/tls"
	"net/http/httptrace"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/clock"
)

// Audit suspicion: on net/http a dial abandoned by request N (it took an idle
// connection instead) keeps firing N's trace hooks, which are the sender's
// one tracer, while request N+1 runs. Dial phases are captured at GotConn
// only for a new connection, so late events never reach a reused request,
// and a request that dials its own connection keeps its own spans (marks
// take the latest event, connect start the first after reset).
func TestAbandonedDialEventsDoNotLandInTheNextRequest(t *testing.T) {
	tr := newTracer()
	h := tr.trace
	var p phaseTimes
	// N: starts a dial, then gets an idle connection.
	tr.reset()
	h.ConnectStart("tcp", "x")
	h.GotConn(httptrace.GotConnInfo{Reused: true})
	tr.result(time.Now(), &p)
	if p.conn != connReused || p.d[phaseConnect] >= 0 || p.d[phaseTLS] >= 0 {
		t.Fatalf("N: %+v", p)
	}
	// N+1 reuses a connection while N's dial finishes.
	tr.reset()
	h.ConnectDone("tcp", "x", nil)
	h.TLSHandshakeStart()
	time.Sleep(2 * time.Millisecond)
	h.TLSHandshakeDone(tls.ConnectionState{}, nil)
	h.GotConn(httptrace.GotConnInfo{Reused: true})
	tr.result(time.Now(), &p)
	if p.conn != connReused || p.d[phaseConnect] >= 0 || p.d[phaseTLS] >= 0 {
		t.Fatalf("N+1 (reused) took the abandoned dial's phases: %+v", p)
	}
	// N+2 dials its own connection; N+1's abandoned dial events came first.
	tr.reset()
	staleAt := clock.Now()
	h.TLSHandshakeStart() // stale
	h.ConnectStart("tcp", "y")
	time.Sleep(time.Millisecond)
	h.ConnectDone("tcp", "y", nil)
	h.TLSHandshakeStart()
	time.Sleep(time.Millisecond)
	h.TLSHandshakeDone(tls.ConnectionState{}, nil)
	doneAt := clock.Now()
	h.GotConn(httptrace.GotConnInfo{})
	h.TLSHandshakeDone(tls.ConnectionState{}, nil) // after GotConn: ignored
	tr.result(time.Now(), &p)
	if p.conn != connNew || p.d[phaseConnect] <= 0 || p.d[phaseTLS] <= 0 {
		t.Fatalf("N+2: %+v", p)
	}
	// Connect and the real handshake are disjoint spans inside
	// [staleAt, doneAt]; a TLS span from the stale start would cover the
	// connect too, so the two would add up to more than that window. No
	// wall-clock bounds: a loaded runner may sleep far longer than 1 ms,
	// and on Windows a 1 ms sleep can measure 0.94 ms on brench's clock.
	if p.d[phaseConnect]+p.d[phaseTLS] > doneAt.Sub(staleAt) {
		t.Fatalf("N+2: TLS %v starts at the stale handshake (connect %v, window %v)", p.d[phaseTLS], p.d[phaseConnect], doneAt.Sub(staleAt))
	}
}
