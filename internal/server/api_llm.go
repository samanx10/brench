package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/llm"
	"github.com/samanx10/brench/internal/models"
)

// LLM benchmark API:
//
//	POST   /api/llm        start a sweep (body: models.LLMConfig, plus optional "name"); 202 + {id}
//	GET    /api/llm        list runs, newest first (?limit=)
//	GET    /api/llm/{id}   one run (status "running" while in progress)
//	POST   /api/llm/{id}/stop  cancel a running sweep
//	GET    /api/llm/{id}/report.html[?download=1]  self-contained HTML report
//	GET    /api/llm/{id}/csv   one row per concurrency level (render.LLMLevelsCSV)
//
// API keys are not accepted over this API: the server reads one from the
// environment variable named by BRENCH_LLM_API_KEY_ENV, if set, and sends it
// only to the hosts BRENCH_LLM_API_KEY_HOSTS lists (llm.ServiceKey). One LLM run
// at a time; finished runs are kept in llm-runs.json next to the test store.

const maxLLMHistory = 200

type llmAPI struct {
	srv     *Server
	mu      sync.Mutex
	runs    map[string]*models.LLMRun
	order   []string
	cancel  context.CancelFunc
	running string
	path    string
}

func (s *Server) registerLLM() {
	a := &llmAPI{srv: s, runs: map[string]*models.LLMRun{}}
	if p := s.config.StorePath; p != "" {
		a.path = filepath.Join(filepath.Dir(p), "llm-runs.json")
		a.load()
	}
	s.mux.HandleFunc("/api/llm", a.handleRoot)
	s.mux.HandleFunc("/api/llm/", a.handleSub)
}

func (a *llmAPI) load() {
	b, err := os.ReadFile(a.path)
	if err != nil {
		return
	}
	var runs []models.LLMRun
	if err := json.Unmarshal(b, &runs); err != nil {
		slog.Error("llm store unreadable", "err", err)
		return
	}
	for i := range runs {
		r := redactLLM(runs[i]) // runs saved before the base URL was redacted
		a.runs[r.ID] = &r
		a.order = append(a.order, r.ID)
	}
}

// persistLocked writes finished runs. Caller holds a.mu.
func (a *llmAPI) persistLocked() {
	if a.path == "" {
		return
	}
	var runs []models.LLMRun
	for _, id := range a.order {
		if r := a.runs[id]; r.Status != "running" {
			runs = append(runs, *r)
		}
	}
	b, err := json.Marshal(runs)
	if err == nil {
		_ = os.MkdirAll(filepath.Dir(a.path), 0o755)
		tmp := a.path + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, a.path)
		}
	}
	if err != nil {
		slog.Error("llm store save failed", "err", err)
	}
}

func (a *llmAPI) handleRoot(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.list(w, r)
	case http.MethodPost:
		a.create(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (a *llmAPI) create(w http.ResponseWriter, r *http.Request) {
	if !a.srv.allowCreate(clientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit: max 10 runs per minute per IP"})
		return
	}
	var body struct {
		models.LLMConfig
		Name string `json:"name"`
	}
	if err := decodeStart(w, r, &body, nil); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	cfg := body.LLMConfig
	limits := a.srv.runLimits()
	if err := llm.ValidateWith(&cfg, limits); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := llm.CheckServerLimits(cfg, limits); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	opt := llm.Options{AllowPrivate: limits.AllowPrivate, AllowLoopback: limits.AllowLoopback}
	key, err := llm.ServiceKey(cfg.BaseURL, os.Getenv)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	opt.APIKey = key
	a.mu.Lock()
	if a.running != "" {
		a.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "an LLM run is already in progress", "id": a.running})
		return
	}
	id := "llm-" + generateID()
	run := &models.LLMRun{SchemaVersion: models.SchemaVersion, ID: id, Name: body.Name, CreatedAt: time.Now().UTC(), Status: "running", Config: redactLLM(models.LLMRun{Config: cfg}).Config}
	ctx, cancel := context.WithCancel(context.Background())
	a.runs[id], a.running, a.cancel = run, id, cancel
	a.order = append(a.order, id)
	a.mu.Unlock()

	go func() {
		defer cancel()
		res := llm.RunWithin(ctx, cfg, opt, limits)
		res.ID, res.Name, res.CreatedAt = id, body.Name, run.CreatedAt
		res = redactLLM(res) // history, the API and llm-runs.json never hold the URL's login or key
		a.mu.Lock()
		defer a.mu.Unlock()
		a.runs[id] = &res
		a.running, a.cancel = "", nil
		for len(a.order) > maxLLMHistory {
			delete(a.runs, a.order[0])
			a.order = a.order[1:]
		}
		a.persistLocked()
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"id": id, "status": "running"})
}

func (a *llmAPI) list(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = min(v, maxLLMHistory)
	}
	a.mu.Lock()
	out := make([]models.LLMRun, 0, len(a.order))
	for _, id := range a.order {
		out = append(out, *a.runs[id])
	}
	a.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	total := len(out)
	if len(out) > limit {
		out = out[:limit]
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": out, "total": total})
}

func (a *llmAPI) handleSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/llm/"), "/")
	id, action, _ := strings.Cut(rest, "/")
	a.mu.Lock()
	run, ok := a.runs[id]
	var cp models.LLMRun
	if ok {
		cp = *run
	}
	a.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "llm run not found"})
		return
	}
	switch {
	case action == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, cp)
	case action == "report.html" && r.Method == http.MethodGet:
		serveLLMReportHTML(w, r, redactLLM(cp))
	case action == "csv" && r.Method == http.MethodGet:
		serveLLMCSV(w, r, redactLLM(cp))
	case action == "stop" && r.Method == http.MethodPost:
		a.mu.Lock()
		stopping := a.running == id && a.cancel != nil
		if stopping {
			a.cancel()
		}
		a.mu.Unlock()
		if !stopping { // already over: say how it ended, not "stopping"
			writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": cp.Status})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"id": id, "status": "stopping"})
	default:
		route(w, r, action, map[string][]string{"": {http.MethodGet}, "report.html": {http.MethodGet}, "csv": {http.MethodGet}, "stop": {http.MethodPost}})
	}
}
