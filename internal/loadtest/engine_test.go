package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"api-benchmark/internal/models"
)

func TestEngineSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte("ok"))
	}))
	defer srv.Close()

	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	cfg := models.TestConfig{
		URL:               srv.URL,
		Method:            "GET",
		DurationSeconds:   2,
		Workers:           5,
		RequestsPerSecond: 0,
		TimeoutSeconds:    5,
	}
	e := NewEngine("test1", cfg, limits)
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	// wait completion
	timeout := time.After(4 * time.Second)
	tick := time.Tick(200 * time.Millisecond)
	for {
		select {
		case <-timeout:
			t.Fatalf("timeout waiting for completion, status %s", e.Status())
		case <-tick:
			if e.Status() == models.StatusCompleted || e.Status() == models.StatusCancelled {
				goto done
			}
		}
	}
done:
	snap := e.MetricsSnapshot()
	if snap.TotalRequests == 0 {
		t.Fatalf("no requests recorded")
	}
	if snap.SuccessfulRequests == 0 {
		t.Fatalf("no success")
	}
	if snap.StatusCodes[200] == 0 {
		t.Fatalf("no 200")
	}
}

func TestEngineHandles500AsFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	cfg := models.TestConfig{
		URL: srv.URL, Method: "GET", DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5,
	}
	e := NewEngine("t500", cfg, limits)
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("start %v", err)
	}
	time.Sleep(1500 * time.Millisecond)
	snap := e.MetricsSnapshot()
	if snap.FailedRequests == 0 {
		t.Fatalf("expected failures for 500")
	}
}

func TestEngineTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		w.WriteHeader(200)
	}))
	defer srv.Close()
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	cfg := models.TestConfig{
		URL: srv.URL, Method: "GET", DurationSeconds: 2, Workers: 2, TimeoutSeconds: 1,
	}
	e := NewEngine("tto", cfg, limits)
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("start %v", err)
	}
	time.Sleep(2500 * time.Millisecond)
	snap := e.MetricsSnapshot()
	if snap.Errors["timeout"] == 0 && snap.FailedRequests == 0 {
		t.Fatalf("expected timeout errors, got %+v", snap)
	}
}

func TestEngineCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(10 * time.Millisecond)
		w.WriteHeader(200)
	}))
	defer srv.Close()
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	cfg := models.TestConfig{
		URL: srv.URL, Method: "GET", DurationSeconds: 10, Workers: 5, TimeoutSeconds: 5,
	}
	e := NewEngine("tcancel", cfg, limits)
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("start %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	e.Stop()
	time.Sleep(500 * time.Millisecond)
	st := e.Status()
	if st != models.StatusCancelled && st != models.StatusCompleted && st != models.StatusStopping {
		t.Fatalf("unexpected status after stop: %s", st)
	}
}

func TestEngineRateLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	cfg := models.TestConfig{
		URL: srv.URL, Method: "GET", DurationSeconds: 2, Workers: 5, RequestsPerSecond: 10, TimeoutSeconds: 5,
	}
	e := NewEngine("trate", cfg, limits)
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("start %v", err)
	}
	time.Sleep(2300 * time.Millisecond)
	snap := e.MetricsSnapshot()
	// 10 rps *2s ≈ 20, allow some variance
	if snap.TotalRequests < 10 || snap.TotalRequests > 40 {
		t.Fatalf("rate limited total %d out of expected ~20", snap.TotalRequests)
	}
}
