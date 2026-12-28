package loadtest

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestProtocolPayloadTemplatesRefused: WebSocket and gRPC payloads are sent
// as written, so a template there would go out as its raw text. It is
// refused before the run.
func TestProtocolPayloadTemplatesRefused(t *testing.T) {
	ws := func(msg, expect string) models.TestConfig {
		return models.TestConfig{Protocol: models.ProtocolWebSocket, URL: "ws://127.0.0.1:1/ws", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 5,
			WebSocket: &models.WebSocketConfig{Message: msg, Expect: expect}}
	}
	grpc := func(data string) models.TestConfig {
		return models.TestConfig{Protocol: models.ProtocolGRPC, URL: "127.0.0.1:1", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 5,
			GRPC: &models.GRPCConfig{Method: "pkg.Svc/Get", Data: data, Plaintext: true}}
	}
	for _, tc := range []struct {
		cfg  models.TestConfig
		want string
	}{
		{ws(`{"id":"{{.Vars.id}}"}`, ""), "websocket.message holds a template ({{.Vars.id}})"},
		{ws("hi", "{{.Data.x}}"), "websocket.expect holds a template"},
		{grpc(`{"n": {{randInt 1 9}}}`), "grpc.data holds a template ({{randInt 1 9}})"},
		{ws(`{"a":"{{"}`, ""), ""},    // not a template: sent as written
		{ws(`{"id":"r1"}`, "r1"), ""}, // vars already filled
		{grpc(`{"id":"42"}`), ""},
	} {
		err := ValidateConfig(tc.cfg, testLimits())
		if tc.want == "" {
			if err != nil {
				t.Errorf("%+v: %v", tc.cfg.WebSocket, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("error %v, want %q", err, tc.want)
		}
	}
}
