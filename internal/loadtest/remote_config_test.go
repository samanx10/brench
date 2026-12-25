package loadtest

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestCheckRemoteConfigRefusesLocalFiles(t *testing.T) {
	ok := []models.TestConfig{
		{URL: "https://example.com/"},
		{Protocol: models.ProtocolWebSocket, URL: "wss://example.com/", WebSocket: &models.WebSocketConfig{Message: "hi"}},
		{Protocol: models.ProtocolGRPC, URL: "example.com:443", GRPC: &models.GRPCConfig{Method: "a.B/C", Data: `{}`}},
	}
	for _, c := range ok {
		if err := CheckRemoteConfig(c); err != nil {
			t.Errorf("%+v refused: %v", c, err)
		}
	}
	bad := models.TestConfig{Protocol: models.ProtocolGRPC, URL: "example.com:443", GRPC: &models.GRPCConfig{Method: "a.B/C", Protoset: "/etc/passwd"}}
	err := CheckRemoteConfig(bad)
	if err == nil || !strings.Contains(err.Error(), "grpc.protoset") {
		t.Fatalf("protoset path not refused: %v", err)
	}
	if strings.Contains(err.Error(), "/etc/passwd") {
		t.Errorf("error echoes the path: %v", err)
	}
}
