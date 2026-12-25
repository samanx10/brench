package protowords

import (
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestOf(t *testing.T) {
	ws := func(mode string) models.TestConfig {
		return models.TestConfig{Protocol: models.ProtocolWebSocket, WebSocket: &models.WebSocketConfig{Mode: mode}}
	}
	grpc := models.TestConfig{Protocol: models.ProtocolGRPC}
	cases := []struct {
		name   string
		cfg    models.TestConfig
		env    *models.Environment
		stream *models.StreamStats
		one    string
		rate   string
		gap    bool
	}{
		{"http", models.TestConfig{URL: "http://h/"}, nil, nil, "request", "req/s", false},
		{"ws echo", ws(""), nil, nil, "message", "msg/s", false},
		{"ws connect", ws(models.WSModeConnect), nil, nil, "handshake", "handshakes/s", false},
		{"ws subscribe", ws(models.WSModeSubscribe), nil, nil, "message", "msg/s", true},
		{"ws from env (redacted config)", models.TestConfig{}, &models.Environment{Protocol: "websocket connect"}, nil, "handshake", "handshakes/s", false},
		{"grpc unary", grpc, nil, nil, "call", "calls/s", false},
		{"grpc server stream", grpc, &models.Environment{Protocol: "grpc server-streaming"}, nil, "call", "calls/s", false},
		{"grpc bidi from env", grpc, &models.Environment{Protocol: "grpc bidi-streaming"}, nil, "round trip", "round trips/s", false},
		{"grpc bidi from stream", grpc, nil, &models.StreamStats{Kind: models.GRPCBidi}, "round trip", "round trips/s", false},
		{"grpc from env only", models.TestConfig{}, &models.Environment{Protocol: "grpc bidi-streaming"}, nil, "round trip", "round trips/s", false},
	}
	for _, c := range cases {
		w := Of(c.cfg, c.env, c.stream)
		if w.One != c.one || w.Rate != c.rate || w.Gap != c.gap {
			t.Errorf("%s: got %+v", c.name, w)
		}
		if w.IsHTTP() != (c.one == "request") {
			t.Errorf("%s: IsHTTP %v", c.name, w.IsHTTP())
		}
	}
	if (Words{}).IsHTTP() != true || HTTP.Title() != "Requests" {
		t.Error("zero Words should be HTTP; HTTP title Requests")
	}
	if got := Of(grpc, nil, &models.StreamStats{Kind: models.GRPCBidi}).Title(); got != "Round trips" {
		t.Errorf("bidi title %q", got)
	}
	if HTTP.RateLabel(7) != "req/s" || Of(ws(models.WSModeConnect), nil, nil).RateLabel(7) != "rate" || (Words{}).RateLabel(7) != "req/s" {
		t.Error("RateLabel")
	}
}

func TestSay(t *testing.T) {
	in := "Requests queued: 4 requests at 100 req/s, each request waited for a response (send to response), so the slow responses are in service time."
	if got := HTTP.Say(in); got != in {
		t.Errorf("HTTP changed: %s", got)
	}
	w := Of(models.TestConfig{Protocol: models.ProtocolGRPC}, &models.Environment{Protocol: "grpc bidi-streaming"}, nil)
	want := "Round trips queued: 4 round trips at 100 round trips/s, each round trip waited for a reply (send to reply), so the slow replies are in service time."
	if got := w.Say(in); got != want {
		t.Errorf("bidi:\n got %s\nwant %s", got, want)
	}
}
