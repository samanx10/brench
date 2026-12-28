package render

import (
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// A run that missed its SLO (brench run exits 1) got the neutral badge, as
// if no gate had been set; a failed assertion was already red.
func TestRunBadgeColourFollowsTheSLO(t *testing.T) {
	base := models.FinalResult{Test: models.Test{Status: models.StatusCompleted}, Throughput: 40,
		Latency: models.LatencyStats{Count: 80, P99: 27.8}, Metrics: models.MetricsSnapshot{TotalRequests: 80}}
	cases := []struct {
		name string
		edit func(*models.FinalResult)
		want string
	}{
		{"no gate", func(*models.FinalResult) {}, BadgeNeutral},
		{"slo missed", func(r *models.FinalResult) { r.SLO = &models.SLOResult{Pass: false, Spec: "p99<1ms"} }, BadgeFail},
		{"slo met", func(r *models.FinalResult) { r.SLO = &models.SLOResult{Pass: true, Spec: "p99<1s"} }, BadgePass},
		{"slo met, assertion failed", func(r *models.FinalResult) {
			r.SLO = &models.SLOResult{Pass: true}
			r.Assertions = &models.AssertionResult{Passed: false}
		}, BadgeFail},
		{"assertions passed", func(r *models.FinalResult) { r.Assertions = &models.AssertionResult{Passed: true} }, BadgePass},
	}
	for _, tc := range cases {
		r := base
		tc.edit(&r)
		if _, _, c := RunBadgeText(r); c != tc.want {
			t.Errorf("%s: colour %s, want %s", tc.name, c, tc.want)
		}
	}
}
