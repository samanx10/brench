package loadtest

import (
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// A constant-rate ramp that reaches into the measured window (--ramp longer
// than --warmup) sends fewer than rate x duration on purpose, but targetRps
// stayed at the full rate: --rate 100 --ramp 2s -d 2s measured 50 req/s with
// nothing dropped and the verdict said "it fell behind the schedule (50 of
// 100 req/s)". The target is now what the schedule asked for in the window.
func TestRampInsideTheWindowLowersTheTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	for _, c := range []struct {
		ramp, warmup int
		want         float64
	}{{2, 0, 50}, {2, 1, 87.5}, {1, 1, 100}} {
		fr := runEngine(t, models.TestConfig{URL: srv.URL, Method: "GET", Executor: models.ExecutorConstantRate,
			RequestsPerSecond: 100, RampUpSeconds: c.ramp, WarmupSeconds: c.warmup, DurationSeconds: 2, TimeoutSeconds: 2, Workers: 4})
		if math.Abs(fr.TargetRPS-c.want) > 2 {
			t.Errorf("ramp %ds warmup %ds: target %.1f, want %.1f (throughput %.1f)", c.ramp, c.warmup, fr.TargetRPS, c.want, fr.Throughput)
		}
	}
}
