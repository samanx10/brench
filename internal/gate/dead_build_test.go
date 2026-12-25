package gate

import (
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// A current build that completes no request at all passed the interleaved
// gate: its 0 p50 and 0 req/s rounds were dropped as "no ratio" and its
// error rate read 0%.
func TestDeadBuildFailsTheGate(t *testing.T) {
	var base, cur []models.FinalResult
	for i := range 8 {
		base = append(base, round(10+float64(i%3)*0.1, 1000))
		dead := round(0, 0)
		dead.Metrics.TotalRequests, dead.SuccessRate, dead.Latency = 0, 0, models.LatencyStats{}
		cur = append(cur, dead)
	}
	if r := EvaluatePaired(base, cur, DefaultOptions()); r.Status == GatePass {
		t.Fatalf("paired: dead build passes: %s", r.Verdict)
	}
	if errorRate(cur[0]) != 100 {
		t.Fatalf("errorRate of a run with no requests = %v", errorRate(cur[0]))
	}
}
