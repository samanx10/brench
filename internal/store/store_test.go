package store

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func fakeResult(id string, offset time.Duration) models.FinalResult {
	now := time.Now().Add(offset)
	return models.FinalResult{
		Test:       models.Test{ID: id, CreatedAt: now, StartedAt: &now, Status: models.StatusCompleted, Config: models.TestConfig{URL: "https://example.com", Method: "GET"}},
		Metrics:    models.MetricsSnapshot{TestID: id, TotalRequests: 10},
		TimeSeries: []models.MetricsSnapshot{{TestID: id, Timestamp: now}},
	}
}

func TestStoreSaveListDelete(t *testing.T) {
	s, _ := NewMemoryStore(100)
	if err := s.Save(fakeResult("a", 0)); err != nil {
		t.Fatalf("save %v", err)
	}
	if err := s.Save(fakeResult("b", -time.Hour)); err != nil {
		t.Fatalf("save %v", err)
	}
	if s.Count() != 2 {
		t.Fatalf("count %d", s.Count())
	}
	list, total, _ := s.List(10, 0)
	if total != 2 || len(list) != 2 {
		t.Fatalf("list %d %d", total, len(list))
	}
	// newest first
	if list[0].Test.ID != "a" {
		t.Fatalf("order %s", list[0].Test.ID)
	}
	if _, ok := s.Get("a"); !ok {
		t.Fatalf("get a")
	}
	if err := s.Delete("a"); err != nil {
		t.Fatalf("delete %v", err)
	}
	if s.Count() != 1 {
		t.Fatalf("after delete %d", s.Count())
	}
}

func TestStorePrune(t *testing.T) {
	s, _ := NewMemoryStore(3)
	for i := 0; i < 5; i++ {
		_ = s.Save(fakeResult(fmt.Sprintf("id%d", i), time.Duration(-i)*time.Minute))
	}
	if s.Count() != 3 {
		t.Fatalf("prune expected 3 got %d", s.Count())
	}
}

func TestStoreConcurrent(t *testing.T) {
	s, _ := NewMemoryStore(1000)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_ = s.Save(fakeResult(fmt.Sprintf("c%d", n), 0))
			_, _, _ = s.List(10, 0)
			_, _ = s.Get(fmt.Sprintf("c%d", n))
		}(i)
	}
	wg.Wait()
	if s.Count() != 50 {
		t.Fatalf("concurrent count %d", s.Count())
	}
}

func TestFileStorePersistence(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/runs.json"
	s1, err := NewFileStore(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	_ = s1.Save(fakeResult("persist1", 0))
	_ = s1.Save(fakeResult("persist2", -time.Minute))
	if s1.Count() != 2 {
		t.Fatalf("count %d", s1.Count())
	}
	s2, err := NewFileStore(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Count() != 2 {
		t.Fatalf("reload count %d", s2.Count())
	}
	if _, ok := s2.Get("persist1"); !ok {
		t.Fatalf("missing persist1")
	}
}

func TestStoreDownsample(t *testing.T) {
	s, _ := NewMemoryStore(10)
	ts := make([]models.MetricsSnapshot, 8000)
	for i := range ts {
		ts[i] = models.MetricsSnapshot{TestID: "big"}
	}
	r := fakeResult("big", 0)
	r.TimeSeries = ts
	if err := s.Save(r); err != nil {
		t.Fatal(err)
	}
	saved, ok := s.Get("big")
	if !ok {
		t.Fatalf("not found")
	}
	if len(saved.TimeSeries) > 3600 {
		t.Fatalf("not downsampled %d", len(saved.TimeSeries))
	}
}

// schema1Run is a run as the original api-benchmark build wrote it: no
// schemaVersion, cumulative timeSeries, no v2 sections.
const schema1Run = `{
  "test": {"id": "old-1", "config": {"url": "https://example.com", "method": "GET", "headers": {}, "body": "",
    "durationSeconds": 10, "workers": 5, "requestsPerSecond": 0, "rampUpSeconds": 0, "timeoutSeconds": 10},
    "status": "cancelled", "createdAt": "2026-10-01T10:00:00Z", "startedAt": "2026-10-01T10:00:00Z"},
  "metrics": {"testId": "old-1", "status": "cancelled", "elapsedSeconds": 10, "totalRequests": 1000,
    "successfulRequests": 990, "failedRequests": 10, "requestsPerSecond": 100, "avgLatencyMs": 12,
    "p50LatencyMs": 10, "p90LatencyMs": 20, "p95LatencyMs": 25, "p99LatencyMs": 40, "minLatencyMs": 1,
    "maxLatencyMs": 90, "activeWorkers": 0, "statusCodes": {"200": 990, "500": 10}, "errors": {}, "timestamp": "2026-10-01T10:00:10Z"},
  "durationSec": 10, "successRate": 99, "throughput": 100,
  "latency": {"min": 1, "avg": 12, "p50": 10, "p90": 20, "p95": 25, "p99": 40, "max": 90},
  "statusCodes": {"200": 990, "500": 10}, "errors": {},
  "timeSeries": [{"testId": "old-1", "totalRequests": 100, "requestsPerSecond": 100, "timestamp": "2026-10-01T10:00:01Z"}]
}`

func TestLoadsSchema1HistoryAndSkipsDamagedEntries(t *testing.T) {
	path := t.TempDir() + "/runs.json"
	v2 := fakeResult("new-1", 0)
	v2.SchemaVersion = models.SchemaVersion
	v2Bytes, _ := json.Marshal(v2)
	file := "[" + schema1Run + `, {"test": {"id": 42}}, ` + string(v2Bytes) + "]"
	if err := os.WriteFile(path, []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := NewFileStore(path, 10)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if s.Count() != 2 {
		t.Fatalf("count %d, want the two readable runs", s.Count())
	}
	old, ok := s.Get("old-1")
	if !ok || old.SchemaVersion != 1 || old.Latency.P99 != 40 || len(old.TimeSeries) != 1 || old.StatusCodes[500] != 10 {
		t.Fatalf("schema-1 run %+v", old)
	}
	if old.Intervals != nil || old.Omission != nil {
		t.Fatalf("schema-1 run must not gain v2 sections")
	}
	if n, _ := s.Get("new-1"); n.SchemaVersion != models.SchemaVersion {
		t.Fatalf("v2 run schemaVersion %d", n.SchemaVersion)
	}
	// Saving again keeps the old run readable.
	if err := s.Save(fakeResult("new-2", 0)); err != nil {
		t.Fatal(err)
	}
	s2, err := NewFileStore(path, 10)
	if err != nil || s2.Count() != 3 {
		t.Fatalf("reload: %v count %d", err, s2.Count())
	}
}

// History keeps a step's skipped weighted picks across a restart, and a
// history written before the field existed still loads.
func TestStoreKeepsSkippedSteps(t *testing.T) {
	path := t.TempDir() + "/history.json"
	s, err := NewFileStore(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	r := fakeResult("w", 0)
	r.Steps = []models.StepStats{{Name: "login", Requests: 5}, {Name: "item", Requests: 50, Skipped: 9}}
	if err := s.Save(r); err != nil {
		t.Fatal(err)
	}
	s2, err := NewFileStore(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s2.Get("w")
	if !ok || len(got.Steps) != 2 || got.Steps[1].Skipped != 9 || got.Steps[0].Skipped != 0 {
		t.Fatalf("reloaded steps: %+v", got.Steps)
	}
	var old models.FinalResult
	if err := json.Unmarshal([]byte(`{"steps":[{"name":"a","requests":3}]}`), &old); err != nil || old.Steps[0].Skipped != 0 {
		t.Fatalf("old step: %+v %v", old.Steps, err)
	}
}
