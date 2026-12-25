package cli

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/dist"
	"github.com/samanx10/brench/internal/models"
)

// A closed-loop agent line used to read "share 2 workers, 0 calls/s": the
// config's unset rate, not a measurement.
func TestAgentShareTextClosedLoopShowsMeasuredRate(t *testing.T) {
	closed := dist.AgentReport{Share: models.TestConfig{Workers: 2}, Requests: 3000, RPS: 1500}
	if got := agentShareText(closed, "calls/s"); got != "2 workers, 1500.0 calls/s measured" {
		t.Fatalf("closed share %q", got)
	}
	if got := agentShareText(dist.AgentReport{Share: models.TestConfig{Workers: 2}}, "req/s"); strings.Contains(got, "0 req/s") {
		t.Fatalf("failed agent share %q", got)
	}
	open := dist.AgentReport{Share: models.TestConfig{RequestsPerSecond: 200, MaxInFlight: 50}, RPS: 199}
	if got := agentShareText(open, "req/s"); got != "200 req/s" {
		t.Fatalf("constant-rate share %q", got)
	}
}
