package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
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

// handleCreateTest: POST /api/tests (create) + GET /api/tests (list)
func (s *Server) handleCreateTest(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.handleListTests(w, r)
		return
	}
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

	// sanitize scenario if present
	if cfg.Scenario != nil {
		for i := range cfg.Scenario.Steps {
			st := &cfg.Scenario.Steps[i]
			if st.Method == "" {
				st.Method = "GET"
			}
			st.Method = strings.ToUpper(st.Method)
			if st.Weight < 0 {
				st.Weight = 1
			}
			if st.Weight == 0 {
				st.Weight = 1
			}
			// sanitize step headers
			sanitizedStep := make(map[string]string, len(st.Headers))
			for k, v := range st.Headers {
				k = strings.TrimSpace(k)
				if k == "" {
					continue
				}
				lk := strings.ToLower(k)
				if lk == "content-length" || lk == "host" || lk == "connection" {
					continue
				}
				sanitizedStep[k] = v
			}
			st.Headers = sanitizedStep
		}
	}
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
	s.persistEngine(engine)

	slog.Info("test created", "id", id, "method", cfg.Method, "url", cfg.URL, "workers", cfg.Workers, "duration", cfg.DurationSeconds, "ip", ip, "requestID", r.Context().Value(ctxKeyRequestID))
	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"id":     id,
		"status": engine.Status(),
		"config": cfg,
	})
}

func (s *Server) handleListTests(w http.ResponseWriter, r *http.Request) {
	limit := 50
	offset := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			offset = n
		}
	}
	// clamp limit/offset
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	if s.store != nil {
		list, total, err := s.store.List(limit, offset)
		if err == nil {
			// merge active engines not yet persisted (to show running tests) if on first page
			if offset == 0 {
				s.mu.Lock()
				seen := make(map[string]bool, len(list))
				for _, fr := range list {
					seen[fr.Test.ID] = true
				}
				for id, eng := range s.engines {
					if !seen[id] {
						// prepend active test
						fr := eng.FinalResult()
						list = append([]models.FinalResult{fr}, list...)
						total++
						if len(list) > limit {
							list = list[:limit]
						}
					}
				}
				s.mu.Unlock()
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"tests":  list,
				"total":  total,
				"limit":  limit,
				"offset": offset,
			})
			return
		}
	}
	// fallback: list from engines map
	s.mu.Lock()
	var tests []models.FinalResult
	for _, eng := range s.engines {
		tests = append(tests, eng.FinalResult())
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"tests":  tests,
		"total":  len(tests),
		"limit":  limit,
		"offset": offset,
	})
}

// handles /api/tests/{id}, /api/tests/{id}/stop, /api/tests/{id}/results, /api/tests/{id}/report.html, DELETE
func (s *Server) handleTestSubroutes(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/tests/")
	if path == "" {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(path, "/")
	id := parts[0]

	// handle delete first (from either store or engines)
	if len(parts) == 1 && r.Method == http.MethodDelete {
		s.mu.Lock()
		_, hasEngine := s.engines[id]
		if hasEngine {
			delete(s.engines, id)
			if s.current != nil && s.current.ID() == id {
				s.current.Stop()
				s.current = nil
			}
		}
		s.mu.Unlock()
		if s.store != nil {
			if err := s.store.Delete(id); err != nil && !hasEngine {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "test not found"})
				return
			}
		} else if !hasEngine {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "test not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "deleted", "id": id})
		return
	}

	// try engine first
	s.mu.Lock()
	engine, ok := s.engines[id]
	s.mu.Unlock()
	if ok {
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
		if len(parts) == 2 && parts[1] == "report.html" && r.Method == http.MethodGet {
			result := engine.FinalResult()
			s.serveReportHTML(w, r, result)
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
		return
	}

	// fallback to store for completed runs no longer in memory
	if s.store != nil {
		if fr, found := s.store.Get(id); found {
			if len(parts) == 2 && parts[1] == "results" && r.Method == http.MethodGet {
				writeJSON(w, http.StatusOK, fr)
				return
			}
			if len(parts) == 2 && parts[1] == "report.html" && r.Method == http.MethodGet {
				s.serveReportHTML(w, r, fr)
				return
			}
			if len(parts) == 1 && r.Method == http.MethodGet {
				writeJSON(w, http.StatusOK, map[string]interface{}{
					"id":      fr.Test.ID,
					"status":  fr.Test.Status,
					"config":  fr.Test.Config,
					"metrics": fr.Metrics,
					"error":   fr.Test.Error,
					"result":  fr,
				})
				return
			}
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "test not found"})
}

func (s *Server) serveReportHTML(w http.ResponseWriter, r *http.Request, fr models.FinalResult) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	lat := fr.Latency
	if lat.Avg == 0 && fr.Metrics.AvgLatencyMs != 0 {
		lat = models.LatencyStats{Min: fr.Metrics.MinLatencyMs, Avg: fr.Metrics.AvgLatencyMs, P50: fr.Metrics.P50LatencyMs, P90: fr.Metrics.P90LatencyMs, P95: fr.Metrics.P95LatencyMs, P99: fr.Metrics.P99LatencyMs, Max: fr.Metrics.MaxLatencyMs}
	}
	statusRows := ""
	for code, count := range fr.StatusCodes {
		statusRows += fmt.Sprintf("<tr><td>%d</td><td>%d</td></tr>", code, count)
	}
	if statusRows == "" {
		statusRows = "<tr><td colspan=2>no data</td></tr>"
	}
	errorRows := ""
	for k, v := range fr.Errors {
		errorRows += fmt.Sprintf("<tr><td>%s</td><td>%d</td></tr>", html.EscapeString(k), v)
	}
	if errorRows == "" {
		errorRows = "<tr><td colspan=2>no errors</td></tr>"
	}
	assertRows := "<tr><td colspan=2>no assertions</td></tr>"
	assertBadge := ""
	if fr.Assertions != nil {
		if fr.Assertions.Passed {
			assertBadge = `<span style="background:#059669;color:#fff;padding:2px 6px;border-radius:4px">PASSED</span>`
			assertRows = "<tr><td colspan=2>all assertions passed</td></tr>"
		} else {
			assertBadge = `<span style="background:#dc2626;color:#fff;padding:2px 6px;border-radius:4px">FAILED</span>`
			assertRows = ""
			for _, f := range fr.Assertions.Failures {
				assertRows += fmt.Sprintf("<tr><td colspan=2>%s</td></tr>", html.EscapeString(f))
			}
		}
	}
	htmlBody := fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><title>Report %s</title><style>body{font-family:system-ui;padding:24px;max-width:900px;margin:auto}h1{font-size:22px}table{border-collapse:collapse;width:100%%;margin:12px 0}th,td{border:1px solid #ddd;padding:8px;text-align:left}th{background:#f5f5f5} .muted{color:#666}</style></head><body>
<h1>Benchmark Report — %s %s</h1>
<p class="muted">%s • %s • %s</p>
<table><tr><th>Metric</th><th>Value</th></tr>
<tr><td>Duration</td><td>%.2fs</td></tr>
<tr><td>Total Requests</td><td>%d</td></tr>
<tr><td>Success Rate</td><td>%.2f%%</td></tr>
<tr><td>Throughput</td><td>%.1f req/sec</td></tr>
<tr><td>Avg Latency</td><td>%.1f ms</td></tr>
<tr><td>P50</td><td>%.1f ms</td></tr>
<tr><td>P95</td><td>%.1f ms</td></tr>
<tr><td>P99</td><td>%.1f ms</td></tr>
<tr><td>Min / Max</td><td>%.1f / %.1f ms</td></tr>
</table>
<h3>Assertions %s</h3><table><tr><th>Result</th></tr>%s</table>
<h3>Status Codes</h3><table><tr><th>Code</th><th>Count</th></tr>%s</table>
<h3>Errors</h3><table><tr><th>Error</th><th>Count</th></tr>%s</table>
<p class="muted">Config: %s %s — Workers %d Duration %ds RPS %d</p>
<pre>%s</pre>
</body></html>`,
		html.EscapeString(fr.Test.ID),
		html.EscapeString(fr.Test.ID), assertBadge,
		html.EscapeString(fr.Test.Config.Method),
		html.EscapeString(fr.Test.Config.URL),
		html.EscapeString(fr.Test.Status),
		fr.DurationSec, fr.Metrics.TotalRequests, fr.SuccessRate, fr.Throughput, lat.Avg, lat.P50, lat.P95, lat.P99, lat.Min, lat.Max,
		assertBadge, assertRows,
		statusRows, errorRows,
		html.EscapeString(fr.Test.Config.Method), html.EscapeString(fr.Test.Config.URL), fr.Test.Config.Workers, fr.Test.Config.DurationSeconds, fr.Test.Config.RequestsPerSecond,
		html.EscapeString(fmt.Sprintf("%+v", fr)),
	)
	w.Write([]byte(htmlBody))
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
