package loadtest

import (
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestEvaluateAssertionsPass(t *testing.T) {
	a := &models.Assertions{MaxP95Ms: 100, MaxAvgMs: 80, MaxErrorRate: 1, MinSuccessRate: 99}
	snap := models.MetricsSnapshot{TotalRequests: 100, SuccessfulRequests: 99, FailedRequests: 1}
	lat := models.LatencyStats{P95: 50, Avg: 40}
	res := EvaluateAssertions(a, snap, lat, 99)
	if res == nil || !res.Passed {
		t.Fatalf("expected pass got %+v", res)
	}
}

func TestEvaluateAssertionsFail(t *testing.T) {
	a := &models.Assertions{MaxP95Ms: 10, MinSuccessRate: 100}
	snap := models.MetricsSnapshot{TotalRequests: 100, SuccessfulRequests: 90, FailedRequests: 10, StatusCodes: map[int]int64{200: 90, 500: 10}}
	lat := models.LatencyStats{P95: 50}
	res := EvaluateAssertions(a, snap, lat, 90)
	if res == nil || res.Passed {
		t.Fatalf("expected fail got %+v", res)
	}
	if len(res.Failures) < 2 {
		t.Fatalf("expected 2 failures got %v", res.Failures)
	}
}

func TestEvaluateAssertionsRequireStatus(t *testing.T) {
	a := &models.Assertions{RequireStatus: map[int]bool{200: true}}
	snap := models.MetricsSnapshot{TotalRequests: 2, SuccessfulRequests: 2, StatusCodes: map[int]int64{200: 1, 500: 1}}
	lat := models.LatencyStats{}
	res := EvaluateAssertions(a, snap, lat, 100)
	if res.Passed {
		t.Fatalf("expected fail for 500")
	}
}

func TestEvaluateAssertionsNil(t *testing.T) {
	if EvaluateAssertions(nil, models.MetricsSnapshot{}, models.LatencyStats{}, 100) != nil {
		t.Fatalf("nil should return nil")
	}
}
