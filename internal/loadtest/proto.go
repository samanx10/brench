package loadtest

import (
	"context"
	"fmt"
	"net"
	"syscall"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
	"golang.org/x/time/rate"
)

// Non-HTTP protocols (WebSocket, gRPC) plug into the same executors,
// recorder, intervals and omission report as HTTP. A protoClient is built
// once per run; each sender gets its own protoSession and calls do once per
// iteration. The sender takes the clock around do, so the latency model is
// the one HTTP uses: corrected latency from the intended send time, service
// time from the real send.
type protoClient interface {
	session(i int) protoSession
	// describe names the protocol and mode for the report environment.
	describe() string
	close()
}

// protoSession is one sender's connection state. It is only used by that
// sender's goroutine.
type protoSession interface {
	// do sends one request and waits for its reply. status is an HTTP
	// status when one is known (a refused WebSocket upgrade), else
	// noStatus. errCat is "" on success.
	// intended is when the request was due (the real start in the closed
	// model) and measured whether it counts, for protocols that keep their
	// own per-message numbers (gRPC streaming).
	do(ctx context.Context, intended time.Time, measured bool) (status int, errCat string)
	close()
}

// noStatus marks a request that has no HTTP status (a WebSocket message, a
// gRPC call). It is not counted in statusCodes; errors carry the outcome.
const noStatus = -1

func newProtoClient(e *Engine, cfg models.TestConfig) (protoClient, error) {
	switch cfg.Protocol {
	case "", models.ProtocolHTTP:
		return nil, nil
	case models.ProtocolWebSocket:
		return newWSClient(e, cfg)
	case models.ProtocolGRPC:
		return newGRPCClient(e, cfg)
	}
	return nil, fmt.Errorf("unknown protocol %q: use http, websocket or grpc", cfg.Protocol)
}

// execProto is exec for a non-HTTP protocol.
func (s *sender) execProto(intended time.Time, measured bool) {
	s.state.busy.Store(true)
	start := clock.Now()
	if intended.IsZero() {
		intended = start
	}
	ctx := s.ctx
	if s.trace {
		s.tp.fresh()
		s.tp.write(s.tpBuf[:])
		ctx = withTraceparent(ctx, string(s.tpBuf[:]))
	}
	status, errCat := s.ps.do(ctx, intended, measured)
	end := clock.Now()
	s.state.busy.Store(false)
	if errCat != "" && s.ctx.Err() != nil {
		if !s.e.drainCut.Load() { // run stopped: an aborted request is not a target error
			return
		}
		errCat = errCutOff
	}
	if measured {
		s.rec.phases = phaseTimes{d: [numPhases]time.Duration{-1, -1, -1, -1, -1}}
		s.finish(0, intended, start, end, status, errCat)
	}
}

// protoDialer returns a dial function with the same SSRF guard and dial
// pacing as the HTTP transport: Control checks every address the socket
// really connects to, after DNS.
func protoDialer(limits models.Limits, dialRate int) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if pol := policyOf(limits); !pol.open() {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip != nil && pol.blockedIP(ip) {
				return errPrivateAddress
			}
			return nil
		}
	}
	if dialRate == 0 {
		dialRate = -1
		if DefaultDialPacing() {
			dialRate = DefaultDialRate
		}
	}
	if dialRate <= 0 {
		return dialer.DialContext
	}
	lim := rate.NewLimiter(rate.Limit(dialRate), min(DefaultDialBurst, dialRate))
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if err := lim.Wait(ctx); err != nil {
			return nil, err
		}
		return dialer.DialContext(ctx, network, addr)
	}
}

// protocolName is Environment.Protocol for a config: "" for HTTP.
func protocolName(cfg models.TestConfig) string {
	switch cfg.Protocol {
	case models.ProtocolWebSocket:
		return "websocket " + wsMode(cfg)
	case models.ProtocolGRPC:
		return "grpc"
	}
	return ""
}
