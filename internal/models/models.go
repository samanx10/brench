package models

import "time"

// TestStatus lifecycle
const (
	StatusIdle      = "idle"
	StatusStarting  = "starting"
	StatusRunning   = "running"
	StatusStopping  = "stopping"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
)

// TestConfig mirrors spec + safety limits
type TestConfig struct {
	URL               string            `json:"url"`
	Method            string            `json:"method"`
	Headers           map[string]string `json:"headers"`
	Body              string            `json:"body"`
	DurationSeconds   int               `json:"durationSeconds"`
	Workers           int               `json:"workers"`
	RequestsPerSecond int               `json:"requestsPerSecond"` // 0 = unlimited (concurrency-based)
	RampUpSeconds     int               `json:"rampUpSeconds"`
	TimeoutSeconds    int               `json:"timeoutSeconds"`
}

// Limits holds safety guardrails (from env)
type Limits struct {
	MaxWorkers            int
	MaxDurationSeconds    int
	MaxRPS                int
	MaxBodyBytes          int
	MaxResponseBodyBytes  int64
	DefaultTimeoutSeconds int
	AllowPrivate          bool
}

// DefaultLimits sensible defaults per spec
func DefaultLimits() Limits {
	return Limits{
		MaxWorkers:            1000,
		MaxDurationSeconds:    3600,
		MaxRPS:                10000,
		MaxBodyBytes:          1 << 20, // 1MB request body
		MaxResponseBodyBytes:  1 << 20, // 1MB response body cap
		DefaultTimeoutSeconds: 10,
		AllowPrivate:          false,
	}
}

// Test holds state for one benchmark run
type Test struct {
	ID        string     `json:"id"`
	Config    TestConfig `json:"config"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"createdAt"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// MetricsSnapshot live metrics pushed over WS every 500ms-1s
type MetricsSnapshot struct {
	TestID             string           `json:"testId"`
	Status             string           `json:"status"`
	ElapsedSeconds     float64          `json:"elapsedSeconds"`
	TotalRequests      int64            `json:"totalRequests"`
	SuccessfulRequests int64            `json:"successfulRequests"`
	FailedRequests     int64            `json:"failedRequests"`
	RequestsPerSecond  float64          `json:"requestsPerSecond"`
	AvgLatencyMs       float64          `json:"avgLatencyMs"`
	P50LatencyMs       float64          `json:"p50LatencyMs"`
	P90LatencyMs       float64          `json:"p90LatencyMs"`
	P95LatencyMs       float64          `json:"p95LatencyMs"`
	P99LatencyMs       float64          `json:"p99LatencyMs"`
	MinLatencyMs       float64          `json:"minLatencyMs"`
	MaxLatencyMs       float64          `json:"maxLatencyMs"`
	ActiveWorkers      int              `json:"activeWorkers"`
	StatusCodes        map[int]int64    `json:"statusCodes"`
	Errors             map[string]int64 `json:"errors"`
	Timestamp          time.Time        `json:"timestamp"`
}

// FinalResult complete summary for export
type FinalResult struct {
	Test        Test              `json:"test"`
	Metrics     MetricsSnapshot   `json:"metrics"`
	DurationSec float64           `json:"durationSec"`
	SuccessRate float64           `json:"successRate"`
	Throughput  float64           `json:"throughput"`
	Latency     LatencyStats      `json:"latency"`
	StatusCodes map[int]int64     `json:"statusCodes"`
	Errors      map[string]int64  `json:"errors"`
	TimeSeries  []MetricsSnapshot `json:"timeSeries"`
}

type LatencyStats struct {
	Min float64 `json:"min"`
	Avg float64 `json:"avg"`
	P50 float64 `json:"p50"`
	P90 float64 `json:"p90"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
	Max float64 `json:"max"`
}
