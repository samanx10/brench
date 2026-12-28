package render

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// A sequence scenario's --rate counts iterations: the poster's load line
// says iterations/s (100 iterations/s of 3 steps is 300 req/s).
func TestRunViewSequenceRate(t *testing.T) {
	r := models.FinalResult{Test: models.Test{Config: models.TestConfig{RequestsPerSecond: 100, Executor: models.ExecutorConstantRate,
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{{Name: "a"}, {Name: "b"}, {Name: "c"}}}}}, TargetRPS: 100}
	if v := buildRunView(r); !strings.Contains(v.load, "constant rate 100 iterations/s") {
		t.Fatalf("load %q", v.load)
	}
	r.Test.Config.Scenario = nil
	if v := buildRunView(r); !strings.Contains(v.load, "req/s") {
		t.Fatalf("plain load %q", v.load)
	}
}
