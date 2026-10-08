package store

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"api-benchmark/internal/models"
)

func fakeResult(id string, offset time.Duration) models.FinalResult {
	now := time.Now().Add(offset)
	return models.FinalResult{
		Test: models.Test{ID: id, CreatedAt: now, StartedAt: &now, Status: models.StatusCompleted, Config: models.TestConfig{URL: "https://example.com", Method: "GET"}},
		Metrics: models.MetricsSnapshot{TestID: id, TotalRequests: 10},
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
	if err != nil { t.Fatal(err) }
	_ = s1.Save(fakeResult("persist1", 0))
	_ = s1.Save(fakeResult("persist2", -time.Minute))
	if s1.Count() != 2 { t.Fatalf("count %d", s1.Count()) }
	s2, err := NewFileStore(path, 10)
	if err != nil { t.Fatal(err) }
	if s2.Count() != 2 { t.Fatalf("reload count %d", s2.Count()) }
	if _, ok := s2.Get("persist1"); !ok { t.Fatalf("missing persist1") }
}

func TestStoreDownsample(t *testing.T) {
	s, _ := NewMemoryStore(10)
	ts := make([]models.MetricsSnapshot, 8000)
	for i := range ts { ts[i] = models.MetricsSnapshot{TestID: "big"} }
	r := fakeResult("big", 0)
	r.TimeSeries = ts
	if err := s.Save(r); err != nil { t.Fatal(err) }
	saved, ok := s.Get("big")
	if !ok { t.Fatalf("not found") }
	if len(saved.TimeSeries) > 3600 { t.Fatalf("not downsampled %d", len(saved.TimeSeries)) }
}
