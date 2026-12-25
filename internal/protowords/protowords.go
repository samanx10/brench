// Package protowords names what one measured record and one unit of
// throughput are in a run's protocol. Every Go place that shows a number uses
// it: the terminal report, the live dashboard, posters, cards and badges, and
// the HTML report. protoOf in web/js/proto.js holds the same table for the
// browser; keep the two in step (TestWordsMatchWebProtoOf checks).
//
// The words follow what the engine records: one record per HTTP request,
// WebSocket echo message, WebSocket handshake (connect), pushed message
// (subscribe: the latency is the gap since the previous one), gRPC unary call,
// gRPC server- or client-streaming call (one stream), and bidi round trip.
package protowords

import (
	"regexp"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// Words is a protocol's vocabulary for one run.
type Words struct {
	Proto string // models.ProtocolHTTP, ProtocolWebSocket or ProtocolGRPC
	Mode  string // WebSocket mode or gRPC call kind; "" for HTTP
	One   string // one record: "request", "message", "handshake", "call", "round trip"
	Many  string // its plural
	Rate  string // throughput unit: "req/s", "msg/s", "handshakes/s", "calls/s", "round trips/s"
	Short string // compact throughput unit for badges: "rps" for HTTP, else Rate
	Label string // "HTTP", "WebSocket echo", "gRPC bidi-streaming"
	// Gap: latency records are gaps between messages the server pushed
	// (WebSocket subscribe), so percentiles are "shorter", not "faster".
	Gap bool
}

// HTTP is the vocabulary of an HTTP run, and of a run that names no protocol.
var HTTP = Words{Proto: models.ProtocolHTTP, One: "request", Many: "requests", Rate: "req/s", Short: "rps", Label: "HTTP"}

// IsHTTP reports whether w is HTTP's vocabulary (the zero Words counts as HTTP).
func (w Words) IsHTTP() bool { return w.Proto == "" || w.Proto == models.ProtocolHTTP }

// Title is Many with a capital first letter: "Requests", "Round trips".
func (w Words) Title() string {
	if w.Many == "" {
		return ""
	}
	return strings.ToUpper(w.Many[:1]) + w.Many[1:]
}

// Of returns the vocabulary of a run. The config names the protocol and the
// WebSocket mode; the gRPC call kind comes from the run's stream block when
// there is one, else from environment.protocol ("grpc bidi-streaming"). The
// environment also stands in for a config whose protocol fields are missing.
// env and stream may be nil.
func Of(cfg models.TestConfig, env *models.Environment, stream *models.StreamStats) Words {
	proto, mode := cfg.Protocol, ""
	if cfg.WebSocket != nil {
		mode = cfg.WebSocket.Mode
	}
	kind := ""
	if env != nil && env.Protocol != "" {
		f := strings.Fields(env.Protocol)
		if proto == "" || proto == models.ProtocolHTTP {
			proto = f[0]
			if len(f) > 1 && proto == models.ProtocolWebSocket {
				mode = f[1]
			}
		}
		if len(f) > 1 && f[0] == models.ProtocolGRPC {
			kind = f[1]
		}
	}
	if stream != nil && stream.Kind != "" {
		kind = stream.Kind
	}
	switch proto {
	case models.ProtocolWebSocket:
		switch mode {
		case models.WSModeConnect:
			return Words{Proto: proto, Mode: mode, One: "handshake", Many: "handshakes", Rate: "handshakes/s", Short: "handshakes/s", Label: "WebSocket connect"}
		case models.WSModeSubscribe:
			return Words{Proto: proto, Mode: mode, One: "message", Many: "messages", Rate: "msg/s", Short: "msg/s", Label: "WebSocket subscribe", Gap: true}
		}
		return Words{Proto: proto, Mode: models.WSModeEcho, One: "message", Many: "messages", Rate: "msg/s", Short: "msg/s", Label: "WebSocket echo"}
	case models.ProtocolGRPC:
		if kind == "" {
			kind = models.GRPCUnary
		}
		if kind == models.GRPCBidi {
			return Words{Proto: proto, Mode: kind, One: "round trip", Many: "round trips", Rate: "round trips/s", Short: "round trips/s", Label: "gRPC " + kind}
		}
		return Words{Proto: proto, Mode: kind, One: "call", Many: "calls", Rate: "calls/s", Short: "calls/s", Label: "gRPC " + kind}
	}
	return HTTP
}

// RateLabel is Rate when it fits in width columns, else "rate": for row
// labels in fixed-width terminal layouts.
func (w Words) RateLabel(width int) string {
	r := w.Rate
	if r == "" {
		r = HTTP.Rate
	}
	if len(r) > width {
		return "rate"
	}
	return r
}

var (
	reRequestsCap = regexp.MustCompile(`\bRequests\b`)
	reRequests    = regexp.MustCompile(`\brequests\b`)
	reRequest     = regexp.MustCompile(`\brequest\b`)
	reReqPerSec   = regexp.MustCompile(`\breq/s\b`)
)

// Say rewrites an HTTP sentence ("requests queued", "req/s", "a response",
// "slow responses")
// in w's words. HTTP sentences come back unchanged.
func (w Words) Say(s string) string {
	if w.IsHTTP() {
		return s
	}
	s = reRequestsCap.ReplaceAllString(s, w.Title())
	s = reRequests.ReplaceAllString(s, w.Many)
	s = reRequest.ReplaceAllString(s, w.One)
	s = reReqPerSec.ReplaceAllString(s, w.Rate)
	s = strings.ReplaceAll(s, "send to response", "send to reply")
	s = strings.ReplaceAll(s, "its response", "its reply")
	s = strings.ReplaceAll(s, "a response", "a reply")
	s = strings.ReplaceAll(s, "slow responses", "slow replies")
	return strings.ReplaceAll(s, "the full response", "the reply")
}
