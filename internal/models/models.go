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

// Assertions defines SLO gates for CI
type Assertions struct {
	MaxP95Ms       float64    `json:"maxP95Ms,omitempty" yaml:"maxP95Ms,omitempty"`
	MaxP99Ms       float64    `json:"maxP99Ms,omitempty" yaml:"maxP99Ms,omitempty"`
	MaxAvgMs       float64    `json:"maxAvgMs,omitempty" yaml:"maxAvgMs,omitempty"`
	MaxErrorRate   float64    `json:"maxErrorRate,omitempty" yaml:"maxErrorRate,omitempty"`     // 0..100 percent
	MinSuccessRate float64    `json:"minSuccessRate,omitempty" yaml:"minSuccessRate,omitempty"` // 0..100
	RequireStatus  map[int]bool `json:"requireStatus,omitempty" yaml:"requireStatus,omitempty"`   // if set, all responses must be in this set
}

type AssertionResult struct {
	Passed   bool     `json:"passed" yaml:"passed"`
	Failures []string `json:"failures,omitempty" yaml:"failures,omitempty"`
}

// Step defines one endpoint in a scenario
type Step struct {
	Method    string            `json:"method" yaml:"method"`
	URL       string            `json:"url" yaml:"url"`
	Headers   map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	Body      string            `json:"body,omitempty" yaml:"body,omitempty"`
	Weight    int               `json:"weight,omitempty" yaml:"weight,omitempty"`       // relative weight for picker (default 1)
	Extractor string            `json:"extractor,omitempty" yaml:"extractor,omitempty"` // jq-like e.g. ".id" or "data.token"
}

// Scenario groups multiple steps (login → create → fetch)
type Scenario struct {
	Name  string `json:"name,omitempty" yaml:"name,omitempty"`
	Steps []Step `json:"steps" yaml:"steps"`
}

// TestConfig mirrors spec + safety limits
type TestConfig struct {
	URL               string            `json:"url" yaml:"url"`
	Method            string            `json:"method" yaml:"method"`
	Headers           map[string]string `json:"headers" yaml:"headers"`
	Body              string            `json:"body" yaml:"body"`
	DurationSeconds   int               `json:"durationSeconds" yaml:"durationSeconds"`
	Workers           int               `json:"workers" yaml:"workers"`
	RequestsPerSecond int               `json:"requestsPerSecond" yaml:"requestsPerSecond"` // 0 = unlimited (concurrency-based)
	RampUpSeconds     int               `json:"rampUpSeconds" yaml:"rampUpSeconds"`
	TimeoutSeconds    int               `json:"timeoutSeconds" yaml:"timeoutSeconds"`
	Assertions        *Assertions       `json:"assertions,omitempty" yaml:"assertions,omitempty"`
	Scenario          *Scenario         `json:"scenario,omitempty" yaml:"scenario,omitempty"`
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
	Assertions  *AssertionResult  `json:"assertions,omitempty"`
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
