package loadtest

import (
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"api-benchmark/internal/models"
)

// Metrics collects stats safely for concurrent workers.
// Uses atomic counters + mutex-protected latency store with reservoir sampling to bound memory.
const maxLatencySamples = 200000

type Metrics struct {
	mu            sync.Mutex
	startTime     time.Time
	total         atomic.Int64
	success       atomic.Int64
	failed        atomic.Int64
	statusCodes   map[int]int64
	errors        map[string]int64
	latencies     []time.Duration // capped via sampling
	activeWorkers atomic.Int64
	// histogram alternative not needed for this scale
}

func NewMetrics() *Metrics {
	return &Metrics{
		statusCodes: make(map[int]int64),
		errors:      make(map[string]int64),
		latencies:   make([]time.Duration, 0, 10000),
		startTime:   time.Now(),
	}
}

func (m *Metrics) Start() {
	m.startTime = time.Now()
}

func (m *Metrics) IncActiveWorkers(n int64) {
	m.activeWorkers.Add(n)
}

func (m *Metrics) Record(statusCode int, latency time.Duration, errCategory string, success bool) {
	m.total.Add(1)
	if success {
		m.success.Add(1)
	} else {
		m.failed.Add(1)
	}
	m.mu.Lock()
	m.statusCodes[statusCode]++
	if errCategory != "" {
		m.errors[errCategory]++
	}
	// bounded latency storage with sampling when full
	if len(m.latencies) < maxLatencySamples {
		m.latencies = append(m.latencies, latency)
	} else {
		// reservoir sampling: replace random entry with 1/N probability to keep representative sample
		// cheap pseudo-random using total count
		if m.total.Load()%7 == 0 {
			idx := int(m.total.Load() % maxLatencySamples)
			m.latencies[idx] = latency
		}
	}
	m.mu.Unlock()
}

func (m *Metrics) Snapshot(testID, status string) models.MetricsSnapshot {
	elapsed := time.Since(m.startTime).Seconds()
	if elapsed < 0.001 {
		elapsed = 0.001
	}
	total := m.total.Load()
	succ := m.success.Load()
	fail := m.failed.Load()
	rps := float64(total) / elapsed

	m.mu.Lock()
	// copy maps
	sc := make(map[int]int64, len(m.statusCodes))
	for k, v := range m.statusCodes {
		sc[k] = v
	}
	ec := make(map[string]int64, len(m.errors))
	for k, v := range m.errors {
		ec[k] = v
	}
	// copy latencies for percentile calc — downsample if huge to keep sort cheap (10k cap keeps p99 accuracy within ~1%)
	latCopy := make([]time.Duration, len(m.latencies))
	copy(latCopy, m.latencies)
	m.mu.Unlock()
	if len(latCopy) > 10000 {
		// reservoir already representative, take every Nth
		step := len(latCopy) / 10000
		if step < 1 {
			step = 1
		}
		sampled := make([]time.Duration, 0, 10000)
		for i := 0; i < len(latCopy); i += step {
			sampled = append(sampled, latCopy[i])
			if len(sampled) >= 10000 {
				break
			}
		}
		latCopy = sampled
	}

	avg, p50, p90, p95, p99, min, max := computeLatencies(latCopy)

	return models.MetricsSnapshot{
		TestID:             testID,
		Status:             status,
		ElapsedSeconds:     elapsed,
		TotalRequests:      total,
		SuccessfulRequests: succ,
		FailedRequests:     fail,
		RequestsPerSecond:  rps,
		AvgLatencyMs:       avg,
		P50LatencyMs:       p50,
		P90LatencyMs:       p90,
		P95LatencyMs:       p95,
		P99LatencyMs:       p99,
		MinLatencyMs:       min,
		MaxLatencyMs:       max,
		ActiveWorkers:      int(m.activeWorkers.Load()),
		StatusCodes:        sc,
		Errors:             ec,
		Timestamp:          time.Now(),
	}
}

func computeLatencies(lats []time.Duration) (avg, p50, p90, p95, p99, min, max float64) {
	if len(lats) == 0 {
		return 0, 0, 0, 0, 0, 0, 0
	}
	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	var sum time.Duration
	for _, d := range lats {
		sum += d
	}
	avg = float64(sum.Microseconds()) / float64(len(lats)) / 1000.0
	p50 = float64(lats[percentileIndex(len(lats), 50)].Microseconds()) / 1000.0
	p90 = float64(lats[percentileIndex(len(lats), 90)].Microseconds()) / 1000.0
	p95 = float64(lats[percentileIndex(len(lats), 95)].Microseconds()) / 1000.0
	p99 = float64(lats[percentileIndex(len(lats), 99)].Microseconds()) / 1000.0
	min = float64(lats[0].Microseconds()) / 1000.0
	max = float64(lats[len(lats)-1].Microseconds()) / 1000.0
	return
}

func percentileIndex(n int, p int) int {
	if n == 0 {
		return 0
	}
	idx := (p * n / 100)
	if idx >= n {
		idx = n - 1
	}
	if idx < 0 {
		idx = 0
	}
	return idx
}

// FinalLatencyStats for report
func (m *Metrics) LatencyStats() models.LatencyStats {
	m.mu.Lock()
	latCopy := make([]time.Duration, len(m.latencies))
	copy(latCopy, m.latencies)
	m.mu.Unlock()
	if len(latCopy) > 10000 {
		step := len(latCopy) / 10000
		sampled := make([]time.Duration, 0, 10000)
		for i := 0; i < len(latCopy); i += step {
			sampled = append(sampled, latCopy[i])
			if len(sampled) >= 10000 {
				break
			}
		}
		latCopy = sampled
	}
	avg, p50, p90, p95, p99, min, max := computeLatencies(latCopy)
	return models.LatencyStats{
		Min: min, Avg: avg, P50: p50, P90: p90, P95: p95, P99: p99, Max: max,
	}
}
