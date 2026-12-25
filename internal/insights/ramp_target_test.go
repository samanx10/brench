package insights

import (
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// The rate-missed rule lowered the expected rate for any ramp, as if the
// ramp started the measured window: with targetRps now the window's
// scheduled average it lowered it twice, and a ramp that ended inside the
// warmup lowered it although the window ran at full rate.
func TestRateMissedReadsRampsOnce(t *testing.T) {
	run := func(ramp, warmup int, target, got float64) bool {
		r := models.FinalResult{
			Test:        models.Test{Status: models.StatusCompleted, Config: models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, RampUpSeconds: ramp, WarmupSeconds: warmup, DurationSeconds: 2}},
			Metrics:     models.MetricsSnapshot{TotalRequests: int64(got * 2), SuccessfulRequests: int64(got * 2)},
			DurationSec: 2, Throughput: got, TargetRPS: target,
		}
		for _, f := range Analyze(r).Findings {
			if f.ID == "rate-missed" {
				return true
			}
		}
		return false
	}
	if !run(2, 0, 50, 25) {
		t.Error("ramp in the window, target already the 50/s average, 25/s measured: no rate-missed")
	}
	if run(2, 0, 50, 50) {
		t.Error("ramp in the window, 50 of 50/s: rate-missed")
	}
	if !run(2, 2, 100, 60) {
		t.Error("ramp ended in the warmup, 60 of 100/s: no rate-missed")
	}
	if run(2, 0, 100, 50) {
		t.Error("older result (target = full rate) with the ramp in the window, 50/s: rate-missed")
	}
}
