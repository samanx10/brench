package cli

import (
	"path/filepath"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestBeginnerExamples checks the recipe configs the getting-started guide
// and the cookbook point at: each loads and validates (TestExamples does the
// strict parse), and between them they cover every protocol and the ramp.
func TestBeginnerExamples(t *testing.T) {
	want := map[string]func(models.TestConfig) bool{
		"simple.yaml":      func(c models.TestConfig) bool { return c.Method == "GET" && c.Workers > 0 },
		"auth.yaml":        func(c models.TestConfig) bool { return c.Method == "POST" && c.Headers["Authorization"] != "" },
		"ramp-up.yaml":     func(c models.TestConfig) bool { return c.RampUpSeconds > 0 && c.RequestsPerSecond > 0 },
		"compare.yaml":     func(c models.TestConfig) bool { return c.RequestsPerSecond > 0 },
		"grpc-unary.yaml":  func(c models.TestConfig) bool { return c.Protocol == models.ProtocolGRPC && c.GRPC.Method != "" },
		"grpc-stream.yaml": func(c models.TestConfig) bool { return c.Protocol == models.ProtocolGRPC && c.GRPC.Method != "" },
		"websocket-echo.yaml": func(c models.TestConfig) bool {
			return c.Protocol == models.ProtocolWebSocket && c.WebSocket.Mode == models.WSModeEcho
		},
		"ci-thresholds.yaml": func(c models.TestConfig) bool {
			return c.Assertions.MaxP99Ms > 0 && len(c.Assertions.RequireStatus) > 0
		},
	}
	for name, ok := range want {
		t.Run(name, func(t *testing.T) {
			c := loadInitFile(t, filepath.Join("..", "..", "examples", name))
			if !ok(c) {
				t.Errorf("%s does not show what the cookbook says: %+v", name, c)
			}
		})
	}
	// The HAR recording imports into a valid scenario (TestInitHAR runs it
	// through brench init as well).
	a, _, errb, _ := testApp(t)
	out := filepath.Join(t.TempDir(), "har.yaml")
	if code := a.Main([]string{"import", "har", filepath.Join("..", "..", "examples", "har", "local-session.har"), "-o", out}); code != ExitOK {
		t.Fatalf("import har: %d %s", code, errb.String())
	}
	if c := loadInitFile(t, out); c.Scenario == nil || len(c.Scenario.Steps) != 3 {
		t.Fatalf("har scenario: %+v", c.Scenario)
	}
}
