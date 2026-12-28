package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/buildinfo"
	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/metrics"
	"github.com/samanx10/brench/internal/models"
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
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
		return
	}
	// inbound rate limit
	ip := clientIP(r)
	if !s.allowCreate(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit: max 10 tests per minute per IP"})
		return
	}

	var cfg models.TestConfig
	if err := decodeStart(w, r, &cfg, nil); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sanitizeConfig(&cfg)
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
		defaultMaxInFlight(&cfg, s.limits)
	}
	if cfg.DurationSeconds == 0 {
		cfg.DurationSeconds = 10
	}
	countDuration(&cfg)

	// only one active test at a time (checked again below, under the same
	// lock that claims the slot: validation resolves names and takes time)
	s.mu.Lock()
	busy := s.busyLocked(w)
	s.mu.Unlock()
	if busy {
		return
	}

	if err := loadtest.CheckRemoteConfig(cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	shown := cfg
	expanded := false
	var rec *envexpand.Recorder // the filled-in values, hidden from errors
	if s.config.ExpandEnv && envexpand.Uses(cfg) {
		t := envexpand.Save(cfg)
		var err error
		if rec, err = s.expandEnvRec(&cfg); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		shown, expanded = t.Restore(cfg), true
	}
	limits := s.runLimits()
	if expanded {
		limits = s.filledLimits(limits)
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": rec.Hide(err.Error())})
		return
	}

	id := generateID()
	if expanded {
		s.shownConfigs.Store(id, shown)
	}
	engine := loadtest.NewEngine(id, cfg, limits)
	engine.EnableControls() // POST /api/tests/{id}/control (api_control.go)
	s.mu.Lock()
	if s.busyLocked(w) {
		s.mu.Unlock()
		s.shownConfigs.Delete(id)
		return
	}
	s.current = engine
	s.engines[id] = engine
	s.testStarting = true // the engine is idle until Start: still busy
	s.mu.Unlock()

	// start async - use background context so engine outlives the HTTP request
	err := engine.Start(context.Background())
	s.mu.Lock()
	s.testStarting = false
	s.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": rec.Hide(err.Error())})
		return
	}
	s.persistEngine(engine)

	slog.Info("test created", "id", id, "method", cfg.Method, "url", loadtest.RedactURL(shown.URL), "workers", cfg.Workers, "duration", cfg.DurationSeconds, "ip", ip, "requestID", r.Context().Value(ctxKeyRequestID))
	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"id":     id,
		"status": engine.Status(),
		// the caller's own config, redacted like history (headers, proxy
		// login, caPem): responses end up in logs and browser devtools
		"config": loadtest.RedactCredentials(loadtest.RedactProtocol(shown)),
	})
}

const errDraining = "a deleted test is still stopping: try again in a moment"

// drainingLocked reports whether a test deleted while it ran is still
// stopping. Caller holds s.mu.
func (s *Server) drainingLocked() bool {
	if s.draining == nil {
		return false
	}
	switch s.draining.Status() {
	case models.StatusRunning, models.StatusStarting, models.StatusStopping:
		return true
	}
	s.draining = nil
	return false
}

// busyLocked writes a 409 and reports true when a test, a comparison or a
// find search (api_find.go) is
// running or being started. Caller holds s.mu.
func (s *Server) busyLocked(w http.ResponseWriter) bool {
	if s.current != nil {
		st := s.current.Status()
		if s.testStarting || st == models.StatusRunning || st == models.StatusStarting || st == models.StatusStopping {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "another test is already running", "activeTestId": s.current.ID()})
			return true
		}
	}
	if s.drainingLocked() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errDraining})
		return true
	}
	if busy := s.activeCompareLocked(); busy != "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a comparison is running", "activeCompareId": busy})
		return true
	}
	if s.findRunning != "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a find search is running", "activeFindId": s.findRunning})
		return true
	}
	return false
}

// maxListLimit is the most runs or comparisons one list request returns.
const maxListLimit = 200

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
	// clamp limit/offset: a limit over the maximum gets the maximum (the
	// docs say "at most 200"), a missing or bad one the default.
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, maxListLimit)
	if offset < 0 {
		offset = 0
	}
	if s.store != nil {
		list, total, err := s.store.List(limit, offset)
		if err == nil {
			for i := range list { // history saved before redaction existed
				list[i].Test.Config = loadtest.RedactCredentials(list[i].Test.Config)
			}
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
						fr := s.shownResult(eng)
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
		tests = append(tests, s.shownResult(eng))
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"tests":  tests,
		"total":  len(tests),
		"limit":  limit,
		"offset": offset,
	})
}

// handles /api/tests/{id}, /api/tests/{id}/stop, /api/tests/{id}/control, /api/tests/{id}/results, /api/tests/{id}/report.html, DELETE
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
				s.draining = s.current // holds the slot until it has stopped
				s.current = nil
			}
		}
		s.mu.Unlock()
		resp := map[string]any{"status": "deleted", "id": id}
		if s.store != nil {
			saved, inStore := s.store.Get(id)
			if err := s.store.Delete(id); err != nil && !hasEngine {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "test not found"})
				return
			} else if err == nil && inStore {
				// kept for undoWindow: Undo, or a reload, can bring it back
				s.trash.put(trashItem{kind: trashRun, id: id, name: runLabel(saved), run: &saved})
				resp["undoSeconds"] = int(undoWindow / time.Second)
			}
		} else if !hasEngine {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "test not found"})
			return
		}
		writeJSON(w, http.StatusOK, resp)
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
		if len(parts) == 2 && parts[1] == "control" && r.Method == http.MethodPost {
			s.handleControl(w, r, engine)
			return
		}
		if len(parts) == 2 && parts[1] == "results" && r.Method == http.MethodGet {
			result := s.shownResult(engine)
			writeJSON(w, http.StatusOK, s.withInsights(result))
			return
		}
		if len(parts) == 2 && parts[1] == "report.html" && r.Method == http.MethodGet {
			result := s.shownResult(engine)
			s.serveReportHTML(w, r, result)
			return
		}
		if len(parts) == 2 && parts[1] == "csv" && r.Method == http.MethodGet {
			serveCSV(w, r, s.shownResult(engine))
			return
		}
		if len(parts) == 1 && r.Method == http.MethodGet {
			snap := engine.MetricsSnapshot()
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"id":      id,
				"status":  engine.Status(),
				"config":  s.shownConfig(id, engine.Config()),
				"metrics": snap,
				"error":   engine.Error(),
			})
			return
		}
		testRouteMismatch(w, r, parts)
		return
	}

	// fallback to store for completed runs no longer in memory
	if s.store != nil {
		if fr, found := s.store.Get(id); found {
			fr.Test.Config = loadtest.RedactCredentials(fr.Test.Config)
			if len(parts) == 2 && parts[1] == "control" && r.Method == http.MethodPost {
				writeJSON(w, http.StatusConflict, map[string]string{"error": loadtest.ErrControlFinished.Error()})
				return
			}
			if len(parts) == 2 && parts[1] == "stop" && r.Method == http.MethodPost {
				// finished before this server started: nothing to stop, as
				// for a finished run still in memory
				writeJSON(w, http.StatusOK, map[string]string{"status": fr.Test.Status, "id": fr.Test.ID})
				return
			}
			if len(parts) == 2 && parts[1] == "results" && r.Method == http.MethodGet {
				writeJSON(w, http.StatusOK, s.withInsights(fr))
				return
			}
			if len(parts) == 2 && parts[1] == "report.html" && r.Method == http.MethodGet {
				s.serveReportHTML(w, r, fr)
				return
			}
			if len(parts) == 2 && parts[1] == "csv" && r.Method == http.MethodGet {
				serveCSV(w, r, fr)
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
			testRouteMismatch(w, r, parts)
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "test not found"})
}

// testRoutes are the methods each /api/tests/{id}[/action] answers.
var testRoutes = map[string][]string{
	"":            {http.MethodGet, http.MethodDelete},
	"stop":        {http.MethodPost},
	"control":     {http.MethodPost},
	"results":     {http.MethodGet},
	"report.html": {http.MethodGet},
	"csv":         {http.MethodGet},
}

// route answers a sub-route no case took: 405 with Allow when action is
// known (routes lists its methods), 404 otherwise.
func route(w http.ResponseWriter, r *http.Request, action string, routes map[string][]string) {
	if allow, ok := routes[action]; ok {
		methodNotAllowed(w, allow...)
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such route: " + r.URL.Path})
}

// testRouteMismatch answers a request for a known test that no route
// took: 405 with Allow for a known action, 404 for an unknown one.
func testRouteMismatch(w http.ResponseWriter, r *http.Request, parts []string) {
	action := ""
	if len(parts) == 2 {
		action = parts[1]
	} else if len(parts) > 2 {
		action = "\x00" // deeper paths are not routes
	}
	route(w, r, action, testRoutes)
}

// methodNotAllowed writes a 405 with the Allow header the RFC asks for.
func methodNotAllowed(w http.ResponseWriter, allow ...string) {
	w.Header().Set("Allow", strings.Join(allow, ", "))
	msg := "use " + allow[0]
	if n := len(allow); n > 1 {
		msg = "use " + strings.Join(allow[:n-1], ", ") + " or " + allow[n-1]
	}
	writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": msg})
}

// onlyGet answers 405 for anything but GET and HEAD and reports whether
// the request may go on.
func onlyGet(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	methodNotAllowed(w, http.MethodGet, http.MethodHead)
	return false
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !onlyGet(w, r) {
		return
	}
	b := buildinfo.Current()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"service":   "brench",
		"version":   b.Version,
		"commit":    b.Commit,
		"date":      b.Date,
		"goVersion": b.GoVersion,
	})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if !onlyGet(w, r) {
		return
	}
	// readiness: ok if server is serving, even if a test is running
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// handleMetrics publishes the current run in the Prometheus text format
// with the same families and labels as brench run --prometheus
// (internal/metrics), plus a test_id label naming the run in the history.
// Without a run it writes a comment only.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if !onlyGet(w, r) {
		return
	}
	s.mu.Lock()
	current := s.current
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if current == nil {
		fmt.Fprintln(w, "# no active test")
		return
	}
	fams, _ := serveCollector(current).Collect()
	if err := metrics.WriteProm(w, fams); err != nil {
		slog.Warn("metrics", "err", err)
	}
}

// serveCollector reads one engine the way brench run --prometheus does.
func serveCollector(e *loadtest.Engine) *metrics.Collector {
	cfg := e.Config()
	proto := cfg.Protocol
	if proto == "" {
		proto = models.ProtocolHTTP
	}
	executor := cfg.Executor
	if executor == "" {
		executor = models.ExecutorClosed
		if cfg.RequestsPerSecond > 0 {
			executor = models.ExecutorConstantRate
		}
	}
	src := func() metrics.Snapshot { return metrics.FromEngine(e.MetricsView(), executor) }
	return metrics.NewCollector(src, metrics.Options{Run: cfg.Name, Protocol: proto, Labels: []metrics.Label{{Name: "test_id", Value: e.ID()}}, Version: buildinfo.Current().Version})
}

func (s *Server) handleWeb(w http.ResponseWriter, r *http.Request) {
	if !onlyGet(w, r) { // the page and its assets; /s/x included
		return
	}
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

// sanitizeConfig trims header names and drops the hop-by-hop headers that
// break the transport (Content-Length, Host, Connection), at the top level
// and in every scenario step, and fills step defaults (GET, weight 1).
func sanitizeConfig(cfg *models.TestConfig) {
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
}

// countDuration gives a fixed-rate run with a request count (the form's
// "Stop after", brench run -n) the length its schedule needs, as brench run
// -n --rate does: the form's duration would cut it short or idle past it.
// A closed loop keeps its duration as the cap; stages set their own.
func countDuration(cfg *models.TestConfig) {
	open := cfg.Executor == models.ExecutorConstantRate || (cfg.Executor == "" && cfg.RequestsPerSecond > 0)
	if cfg.Requests <= 0 || !open || cfg.RequestsPerSecond <= 0 || len(cfg.Stages) > 0 {
		return
	}
	need := loadtest.CountDuration(*cfg, cfg.Requests)
	if need == math.MaxInt64 {
		return
	}
	cfg.DurationSeconds = max(1, int((need+time.Second-1)/time.Second))
}

// defaultMaxInFlight is the CLI's and MCP's rule for a config that names no
// workers: a fixed-rate run is not capped at the 10 default workers in
// flight (that would drop arrivals as soon as latency x rate passed 10) but
// at 1000, or MAX_WORKERS when lower. Call it where the 10 is filled in.
func defaultMaxInFlight(c *models.TestConfig, l models.Limits) {
	rate := c.Executor == models.ExecutorConstantRate || (c.Executor == "" && c.RequestsPerSecond > 0)
	if rate && c.MaxInFlight == 0 {
		c.MaxInFlight = min(1000, max(1, l.MaxWorkers))
	}
}
