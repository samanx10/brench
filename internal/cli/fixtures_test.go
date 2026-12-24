package cli

import (
	"time"

	"github.com/samanx10/brench/internal/models"
)

// fixtureConstantRate is a hand-built schema-v2 result of a constant-rate run
// against a server that stalls, with every optional section filled.
func fixtureConstantRate() models.FinalResult {
	start := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	end := start.Add(12 * time.Second)
	hist := []models.HistogramBucket{}
	le := 0.0625
	counts := []int64{0, 0, 0, 120, 2400, 4100, 1900, 700, 200, 90, 40, 30, 60, 360, 0, 0}
	for _, c := range counts {
		hist = append(hist, models.HistogramBucket{LeMs: le, Count: c})
		le *= 2
	}
	iv := []models.IntervalStat{}
	for i := 1; i <= 10; i++ {
		x := models.IntervalStat{T: float64(i), Requests: 1000, RPS: 1000, OK: 1000, P50Ms: 1.1, P95Ms: 2.0, P99Ms: 3.0, MaxMs: 5}
		if i%2 == 0 {
			x.P99Ms, x.MaxMs, x.Failed, x.OK = 480, 512, 3, 997
		}
		iv = append(iv, x)
	}
	return models.FinalResult{
		SchemaVersion: 2,
		Test: models.Test{
			ID: "cli-123", Status: models.StatusCompleted, CreatedAt: start, StartedAt: &start, EndedAt: &end,
			Config: models.TestConfig{
				Name: "checkout API", URL: "http://127.0.0.1:18090/stall?every=2&for=500", Method: "GET",
				Headers: map[string]string{"Authorization": "Bearer secret-token"}, DurationSeconds: 10, Workers: 10,
				RequestsPerSecond: 1000, TimeoutSeconds: 10, Executor: models.ExecutorConstantRate, MaxInFlight: 1000, WarmupSeconds: 2,
				Assertions: &models.Assertions{MaxP99Ms: 200},
			},
		},
		Metrics: models.MetricsSnapshot{
			Status: models.StatusCompleted, TotalRequests: 10000, SuccessfulRequests: 9985, FailedRequests: 15,
			RequestsPerSecond: 1000, DroppedIterations: 4, StatusCodes: map[int]int64{200: 9985, 503: 12, 0: 3},
			Errors: map[string]int64{"timeout": 3},
		},
		DurationSec: 10, WarmupSec: 2, SuccessRate: 99.85, Throughput: 999.6, TargetRPS: 1000,
		Latency:     models.LatencyStats{Count: 10000, Min: 0.21, Avg: 24.3, StdDev: 88.1, P50: 1.12, P90: 2.31, P95: 3.9, P99: 471, P999: 508, Max: 512.4},
		ServiceTime: &models.LatencyStats{Count: 10000, P50: 1.05, P99: 3.2, Max: 9.8},
		Omission: &models.OmissionReport{Executor: models.ExecutorConstantRate, Corrected: true, ServiceP99Ms: 3.2, CorrectedP99Ms: 471,
			HiddenP99Ms: 467.8, MaxQueueDelayMs: 498, LateStartsPct: 9.7, DroppedIterations: 4,
			Verdict: "p99 is 147x worse than service time shows: the server stalls and requests queue."},
		Phases: &models.PhaseStats{
			DNS:          models.LatencyStats{Count: 12, P50: 0.4, P99: 1.1},
			Connect:      models.LatencyStats{Count: 12, P50: 0.2, P99: 0.6},
			TTFB:         models.LatencyStats{Count: 10000, P50: 1.0, P99: 3.0},
			Transfer:     models.LatencyStats{Count: 10000, P50: 0.01, P99: 0.05},
			ConnReusePct: 99.88, NewConns: 12,
		},
		Histogram:   hist,
		Samples:     []models.Sample{{T: 0.5, LatencyMs: 1.1, Status: 200}},
		StatusCodes: map[int]int64{200: 9985, 503: 12, 0: 3},
		Errors:      map[string]int64{"timeout": 3},
		Intervals:   iv,
		Environment: &models.Environment{BrenchVersion: "v0.2.0", GoVersion: "go1.27.2", OS: "darwin", Arch: "arm64", CPUs: 10, GOMAXPROCS: 10},
		Assertions:  &models.AssertionResult{Passed: false, Failures: []string{"p99 471.00ms > max 200.00ms"}},
	}
}

// fixtureClosedScenario is a closed-loop sequence scenario with per-step stats
// and passing assertions, but no phases, histogram or intervals.
func fixtureClosedScenario() models.FinalResult {
	return models.FinalResult{
		SchemaVersion: 2,
		Test: models.Test{ID: "cli-456", Status: models.StatusCompleted, Config: models.TestConfig{
			Workers: 20, DurationSeconds: 30, TimeoutSeconds: 10,
			Scenario: &models.Scenario{Name: "login-create-fetch", Mode: models.ScenarioSequence, Steps: []models.Step{
				{Name: "login", Method: "POST", URL: "https://api.example.com/login"},
				{Name: "fetch", Method: "GET", URL: "https://api.example.com/items/{{.Vars.id}}"},
			}},
		}},
		Metrics:     models.MetricsSnapshot{TotalRequests: 2000, SuccessfulRequests: 2000, StatusCodes: map[int]int64{200: 2000}},
		DurationSec: 30, SuccessRate: 100, Throughput: 66.7,
		Latency:  models.LatencyStats{Count: 2000, P50: 12, P90: 20, P95: 25, P99: 40, P999: 61, Max: 70, Avg: 13},
		Omission: &models.OmissionReport{Executor: models.ExecutorClosed, Corrected: false, ServiceP99Ms: 40},
		Steps: []models.StepStats{
			{Name: "login", Requests: 1000, Latency: models.LatencyStats{P50: 15, P99: 45}, StatusCodes: map[int]int64{200: 1000}},
			{Name: "fetch", Requests: 1000, Failed: 0, Latency: models.LatencyStats{P50: 9, P99: 30}, StatusCodes: map[int]int64{200: 1000}},
		},
		StatusCodes: map[int]int64{200: 2000},
		Assertions:  &models.AssertionResult{Passed: true},
	}
}

// fixtureSchema1 is shaped like a result saved by api-benchmark (schema 1):
// no schemaVersion, a cumulative timeSeries, none of the v2 sections.
func fixtureSchema1() models.FinalResult {
	return models.FinalResult{
		Test: models.Test{ID: "old", Status: models.StatusCancelled, Config: models.TestConfig{
			URL: "https://example.com", Method: "GET", Workers: 5, DurationSeconds: 5}},
		Metrics:     models.MetricsSnapshot{TotalRequests: 500, SuccessfulRequests: 500, RequestsPerSecond: 100, StatusCodes: map[int]int64{200: 500}},
		DurationSec: 5, SuccessRate: 100, Throughput: 100,
		Latency:     models.LatencyStats{Min: 1, Avg: 3, P50: 2.5, P90: 4, P95: 5, P99: 9, Max: 12},
		StatusCodes: map[int]int64{200: 500},
		TimeSeries:  []models.MetricsSnapshot{{TotalRequests: 100}, {TotalRequests: 200}},
	}
}

// fixtureEmpty is a run that failed before sending anything.
func fixtureEmpty() models.FinalResult {
	return models.FinalResult{Test: models.Test{ID: "x", Status: models.StatusFailed, Error: "dial tcp: connection refused",
		Config: models.TestConfig{URL: "http://127.0.0.1:9/", Method: "GET", Workers: 1, DurationSeconds: 1}}}
}

func timeNowForTest() time.Time { return time.Now() }
