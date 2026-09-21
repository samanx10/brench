package loadtest

import (
	"testing"
	"time"
)

func TestMetricsLatencyAndCounts(t *testing.T) {
	m := NewMetrics()
	m.Start()
	// simulate latencies 10,20,30,40,50 ms
	for i := 1; i <= 5; i++ {
		m.Record(200, time.Duration(i*10)*time.Millisecond, "", true)
	}
	m.Record(500, 100*time.Millisecond, "timeout", false)

	snap := m.Snapshot("id1", "running")
	if snap.TotalRequests != 6 {
		t.Fatalf("total %d want 6", snap.TotalRequests)
	}
	if snap.SuccessfulRequests != 5 || snap.FailedRequests != 1 {
		t.Fatalf("succ/fail %d/%d", snap.SuccessfulRequests, snap.FailedRequests)
	}
	if snap.StatusCodes[200] != 5 || snap.StatusCodes[500] != 1 {
		t.Fatalf("status codes %v", snap.StatusCodes)
	}
	if snap.Errors["timeout"] != 1 {
		t.Fatalf("errors %v", snap.Errors)
	}
	// avg ~ (10+20+30+40+50+100)/6 = 41.6
	if snap.AvgLatencyMs < 40 || snap.AvgLatencyMs > 45 {
		t.Fatalf("avg %f", snap.AvgLatencyMs)
	}
	if snap.MinLatencyMs != 10 {
		t.Fatalf("min %f", snap.MinLatencyMs)
	}
	if snap.MaxLatencyMs != 100 {
		t.Fatalf("max %f", snap.MaxLatencyMs)
	}
	// p50 should be around 30-40
	if snap.P50LatencyMs < 20 || snap.P50LatencyMs > 50 {
		t.Fatalf("p50 %f", snap.P50LatencyMs)
	}
}

func TestMetricsConcurrentSafety(t *testing.T) {
	m := NewMetrics()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			m.Record(200, time.Millisecond, "", true)
		}
		close(done)
	}()
	for i := 0; i < 1000; i++ {
		_ = m.Snapshot("id", "running")
	}
	<-done
	if m.total.Load() != 1000 {
		t.Fatalf("total %d", m.total.Load())
	}
}

func TestMetricsBounded(t *testing.T) {
	m := NewMetrics()
	for i := 0; i < maxLatencySamples+1000; i++ {
		m.Record(200, time.Millisecond, "", true)
	}
	m.mu.Lock()
	n := len(m.latencies)
	m.mu.Unlock()
	if n != maxLatencySamples {
		t.Fatalf("latencies len %d want %d", n, maxLatencySamples)
	}
}
