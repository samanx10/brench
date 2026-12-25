package compare

import (
	"context"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// phaseEngine reports a fixed snapshot phase; only Progress is exercised.
type phaseEngine struct{ phase string }

func (e phaseEngine) Start(context.Context) error { return nil }
func (e phaseEngine) Stop()                       {}
func (e phaseEngine) Wait()                       {}
func (e phaseEngine) Status() string              { return models.StatusRunning }
func (e phaseEngine) Error() string               { return "" }
func (e phaseEngine) MetricsSnapshot() models.MetricsSnapshot {
	return models.MetricsSnapshot{Phase: e.phase}
}
func (e phaseEngine) FinalResult() models.FinalResult { return models.FinalResult{} }
func (e phaseEngine) Histograms() (latency, service *loadtest.Histogram) {
	return nil, nil
}

// Progress says when the running side is still in its warmup, so the web
// view can say "warming up" instead of "round 1".
func TestProgressWarmup(t *testing.T) {
	r, err := New("cmp-w", models.VsConfig{TargetA: "http://127.0.0.1:1/a", TargetB: "http://127.0.0.1:1/b", Rounds: 3, RoundSeconds: 1, Base: models.TestConfig{Workers: 1, TimeoutSeconds: 1}}, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		phase string
		want  bool
	}{{"warmup", true}, {"measure", false}} {
		r.mu.Lock()
		r.round, r.side, r.cur = 1, "a", phaseEngine{tc.phase}
		r.mu.Unlock()
		if p := r.Progress(); p.Warmup != tc.want || p.Label == "" {
			t.Errorf("phase %s: %+v, want warmup=%v", tc.phase, p, tc.want)
		}
	}
	r.mu.Lock()
	r.cur = nil
	r.mu.Unlock()
	if r.Progress().Warmup {
		t.Error("warmup with no side running")
	}
}
