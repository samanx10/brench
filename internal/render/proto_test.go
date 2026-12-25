package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// Posters, cards, badges and the vs HTML/Markdown use the protocol's rate unit,
// never req/s, for WebSocket and gRPC; HTTP keeps req/s.
func TestRenderSpeaksTheProtocol(t *testing.T) {
	run := *load(t, "run-constant.json").Run
	run.Test.Config.Name = "" // the fixture name says req/s
	run.Test.Config.Protocol = models.ProtocolGRPC
	run.Test.Config.GRPC = &models.GRPCConfig{Method: "a.B/C"}
	run.Environment = &models.Environment{Protocol: "grpc unary"}
	for name, s := range map[string]string{"poster": RunPoster(run, Options{}), "og": RunOG(run, Options{}), "badge": RunBadge(run)} {
		if strings.Contains(s, "req/s") || strings.Contains(s, " rps") {
			t.Errorf("grpc %s says req/s", name)
		}
		if !strings.Contains(s, "calls/s") {
			t.Errorf("grpc %s lacks calls/s", name)
		}
		if name != "badge" && (strings.Contains(s, "requests") || strings.Contains(s, "request's")) {
			t.Errorf("grpc %s says requests", name)
		}
	}

	c := *load(t, "vs-node-rust.json").Comparison
	before := c.Metrics[0].Unit
	c.Config.Base.Protocol = models.ProtocolWebSocket
	c.Config.Base.WebSocket = &models.WebSocketConfig{Mode: models.WSModeEcho}
	var md bytes.Buffer
	if err := VsMarkdown(&md, c); err != nil {
		t.Fatal(err)
	}
	rd := ReadVs(c)
	words := rd.Method
	for _, m := range rd.Metrics {
		words += " " + m.A + " " + m.B
	}
	for name, s := range map[string]string{"poster": VsPoster(c, Options{}), "reading": words, "md": md.String()} {
		if strings.Contains(s, "req/s") {
			t.Errorf("ws vs %s says req/s", name)
		}
		if !strings.Contains(s, "msg/s") {
			t.Errorf("ws vs %s lacks msg/s", name)
		}
	}
	if c.Metrics[0].Unit != before {
		t.Error("rendering changed the caller's comparison")
	}
	if s := RunBadge(*load(t, "run-constant.json").Run); !strings.Contains(s, " rps") {
		t.Errorf("HTTP badge changed: %s", s)
	}
}
