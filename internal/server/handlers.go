package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"api-benchmark/internal/loadtest"
	"api-benchmark/internal/models"
)

func generateID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// POST /api/tests
func (s *Server) handleCreateTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// inbound rate limit
	ip := clientIP(r)
	if !s.allowCreate(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit: max 10 tests per minute per IP"})
		return
	}

	var cfg models.TestConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	// sanitize headers: trim, reject hop-by-hop
	sanitized := make(map[string]string, len(cfg.Headers))
	for k, v := range cfg.Headers {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		lk := strings.ToLower(k)
		// block hop-by-hop that break transport; silently drop
		if lk == "content-length" || lk == "host" || lk == "connection" {
			continue
		}
		sanitized[k] = v
	}
	cfg.Headers = sanitized

	// defaults
	if cfg.Method == "" {
		cfg.Method = "GET"
	}
	cfg.Method = strings.ToUpper(cfg.Method)
	if cfg.Headers == nil {
		cfg.Headers = make(map[string]string)
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = s.limits.DefaultTimeoutSeconds
	}
	if cfg.Workers == 0 {
		cfg.Workers = 10
	}
	if cfg.DurationSeconds == 0 {
		cfg.DurationSeconds = 10
	}

	// only one active test at a time
	s.mu.Lock()
	if s.current != nil {
		st := s.current.Status()
		if st == models.StatusRunning || st == models.StatusStarting || st == models.StatusStopping {
			s.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]string{"error": "another test is already running", "activeTestId": s.current.ID()})
			return
		}
	}
	s.mu.Unlock()

	if err := loadtest.ValidateConfig(cfg, s.limits); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	id := generateID()
	engine := loadtest.NewEngine(id, cfg, s.limits)
	s.mu.Lock()
	s.current = engine
	s.engines[id] = engine
	s.mu.Unlock()

	// start async - use background context so engine outlives the HTTP request
	if err := engine.Start(context.Background()); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	slog.Info("test created", "id", id, "method", cfg.Method, "url", cfg.URL, "workers", cfg.Workers, "duration", cfg.DurationSeconds, "ip", ip, "requestID", r.Context().Value(ctxKeyRequestID))
	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"id":     id,
		"status": engine.Status(),
		"config": cfg,
	})
}

// handles /api/tests/{id}, /api/tests/{id}/stop, /api/tests/{id}/results
func (s *Server) handleTestSubroutes(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/tests/")
	if path == "" {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(path, "/")
	id := parts[0]
	s.mu.Lock()
	engine, ok := s.engines[id]
	s.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "test not found"})
		return
	}

	if len(parts) == 2 && parts[1] == "stop" && r.Method == http.MethodPost {
		engine.Stop()
		writeJSON(w, http.StatusOK, map[string]string{"status": engine.Status(), "id": id})
		return
	}
	if len(parts) == 2 && parts[1] == "results" && r.Method == http.MethodGet {
		result := engine.FinalResult()
		writeJSON(w, http.StatusOK, result)
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		snap := engine.MetricsSnapshot()
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"id":      id,
			"status":  engine.Status(),
			"config":  engine.Config(),
			"metrics": snap,
			"error":   engine.Error(),
		})
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "api-benchmark"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	// readiness: ok if server is serving, even if a test is running
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	current := s.current
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintln(w, "# HELP api_benchmark_requests_total Total requests by test")
	fmt.Fprintln(w, "# TYPE api_benchmark_requests_total counter")
	if current != nil {
		snap := current.MetricsSnapshot()
		fmt.Fprintf(w, "api_benchmark_requests_total{test_id=\"%s\",status=\"success\"} %d\n", current.ID(), snap.SuccessfulRequests)
		fmt.Fprintf(w, "api_benchmark_requests_total{test_id=\"%s\",status=\"failed\"} %d\n", current.ID(), snap.FailedRequests)
		fmt.Fprintf(w, "# HELP api_benchmark_rps Current RPS\n")
		fmt.Fprintln(w, "# TYPE api_benchmark_rps gauge")
		fmt.Fprintf(w, "api_benchmark_rps{test_id=\"%s\"} %f\n", current.ID(), snap.RequestsPerSecond)
		fmt.Fprintf(w, "# HELP api_benchmark_latency_ms Latency\n")
		fmt.Fprintln(w, "# TYPE api_benchmark_latency_ms gauge")
		fmt.Fprintf(w, "api_benchmark_latency_ms{test_id=\"%s\",quantile=\"0.5\"} %f\n", current.ID(), snap.P50LatencyMs)
		fmt.Fprintf(w, "api_benchmark_latency_ms{test_id=\"%s\",quantile=\"0.95\"} %f\n", current.ID(), snap.P95LatencyMs)
		fmt.Fprintf(w, "api_benchmark_latency_ms{test_id=\"%s\",quantile=\"0.99\"} %f\n", current.ID(), snap.P99LatencyMs)
	} else {
		fmt.Fprintln(w, "# no active test")
	}
}

func (s *Server) handleWeb(w http.ResponseWriter, r *http.Request) {
	if s.webFS == nil {
		http.Error(w, "web assets not embedded", http.StatusInternalServerError)
		return
	}
	if r.URL.Path == "/" {
		r.URL.Path = "/index.html"
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	data, err := fs.ReadFile(s.webFS, p)
	if err != nil {
		if p != "index.html" {
			if d2, err2 := fs.ReadFile(s.webFS, "index.html"); err2 == nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Write(d2)
				return
			}
		}
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(p, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case strings.HasSuffix(p, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(p, ".js"):
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case strings.HasSuffix(p, ".json"):
		w.Header().Set("Content-Type", "application/json")
	}
	w.Write(data)
}
