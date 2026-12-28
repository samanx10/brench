package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/buildinfo"
	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/find"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// Find API (brench find in the web UI):
//
//	POST /api/find            start a search (body: findRequest); 202 + {id}
//	GET  /api/find            list searches, newest first
//	GET  /api/find/{id}       one search: the steps so far while it runs
//	POST /api/find/{id}/stop  stop a running search
//
// A search runs one fixed-rate engine per step on this machine, under the
// same limits, private-address rule and environment expansion as POST
// /api/tests. It shares the one-run-at-a-time slot with tests and
// comparisons. Finished searches are kept in find-runs.json next to the
// test store.

const maxFindHistory = 100

// findRequest is a TestConfig (the request: url, method, headers, body,
// scenario, checks, TLS, ...) plus brench find's options. slo is the
// TestConfig's own field. warmupSeconds is a pointer so that 0 means no
// warmup and absent means find's default.
type findRequest struct {
	models.TestConfig
	Name          string  `json:"name"`
	Start         int     `json:"start"`
	Max           int     `json:"max"`
	StepSeconds   int     `json:"stepSeconds"`
	WarmupSeconds *int    `json:"warmupSeconds"`
	Precision     float64 `json:"precision"`
	MaxSteps      int     `json:"maxSteps"`
}

// FindRun is one search as the API returns it.
type FindRun struct {
	ID        string    `json:"id"`
	Name      string    `json:"name,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Status is "running" until the search ends, then the search's own
	// status (found, at-max, none, client-limited, failed, cancelled,
	// step-limit).
	Status string `json:"status"`
	// Rate is the rate of the step in progress while running.
	Rate int `json:"rate,omitempty"`
	// Config is the request, redacted like history (auth headers, URL
	// login and query secrets, bodies).
	Config models.TestConfig `json:"config"`
	Result find.Result       `json:"result"`
}

type findAPI struct {
	srv    *Server
	mu     sync.Mutex
	runs   map[string]*FindRun
	order  []string
	cancel context.CancelFunc
	path   string
}

func (s *Server) registerFind() {
	a := &findAPI{srv: s, runs: map[string]*FindRun{}}
	if p := s.config.StorePath; p != "" {
		a.path = filepath.Join(filepath.Dir(p), "find-runs.json")
		a.load()
	}
	s.mux.HandleFunc("/api/find", a.handleRoot)
	s.mux.HandleFunc("/api/find/", a.handleSub)
}

func (a *findAPI) load() {
	b, err := os.ReadFile(a.path)
	if err != nil {
		return
	}
	var runs []FindRun
	if err := json.Unmarshal(b, &runs); err != nil {
		slog.Error("find store unreadable", "err", err)
		return
	}
	for i := range runs {
		r := runs[i]
		a.runs[r.ID] = &r
		a.order = append(a.order, r.ID)
	}
}

// persistLocked writes finished searches. Caller holds a.mu.
func (a *findAPI) persistLocked() {
	if a.path == "" {
		return
	}
	runs := []FindRun{}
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
		slog.Error("find store save failed", "err", err)
	}
}

func (a *findAPI) handleRoot(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		out := make([]FindRun, 0, len(a.order))
		for i := len(a.order) - 1; i >= 0; i-- {
			out = append(out, *a.runs[a.order[i]])
		}
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"runs": out, "total": len(out)})
	case http.MethodPost:
		a.create(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func badRequest(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

// findFlagWords turns find's CLI wording (--start, --max-steps) into the
// API's field names.
var findFlagWords = strings.NewReplacer("--max-steps", "maxSteps", "--precision", "precision", "--start", "start", "--max", "max", "--slo", "slo")

func (a *findAPI) create(w http.ResponseWriter, r *http.Request) {
	s := a.srv
	if !s.allowCreate(clientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit: max 10 tests per minute per IP"})
		return
	}
	var req findRequest
	if err := decodeStart(w, r, &req, nil); err != nil {
		badRequest(w, err.Error())
		return
	}
	cfg := req.TestConfig
	limits := s.runLimits()
	if cfg.Scenario == nil && strings.TrimSpace(cfg.URL) == "" {
		badRequest(w, "url is required (or a scenario)")
		return
	}
	checks, err := slo.Parse(cfg.SLO)
	if err != nil {
		badRequest(w, "slo: "+err.Error())
		return
	}
	o := find.Options{Start: req.Start, Max: req.Max, Precision: req.Precision, MaxSteps: req.MaxSteps, SLO: checks}
	if o.Max == 0 {
		o.Max = limits.MaxRPS
	}
	if o.Max > limits.MaxRPS {
		badRequest(w, "max is over this server's rate limit ("+strconv.Itoa(limits.MaxRPS)+" req/s)")
		return
	}
	if err := o.Validate(); err != nil {
		badRequest(w, findFlagWords.Replace(err.Error()))
		return
	}
	sanitizeConfig(&cfg)
	if cfg.Method == "" {
		cfg.Method = "GET"
	}
	cfg.Method = strings.ToUpper(cfg.Method)
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = limits.DefaultTimeoutSeconds
	}
	if cfg, err = find.StepConfig(cfg, o, req.StepSeconds); err != nil {
		badRequest(w, err.Error())
		return
	}
	cfg.WarmupSeconds = find.DefaultWarmupSeconds
	if req.WarmupSeconds != nil {
		cfg.WarmupSeconds = *req.WarmupSeconds
	}
	if cfg.MaxInFlight == 0 {
		cfg.MaxInFlight = min(find.DefaultMaxInFlight, max(1, limits.MaxWorkers))
	}
	if err := loadtest.CheckRemoteConfig(cfg); err != nil {
		badRequest(w, err.Error())
		return
	}
	shown := cfg
	var rec *envexpand.Recorder // the filled-in values, hidden from errors
	if s.config.ExpandEnv && envexpand.Uses(cfg) {
		t := envexpand.Save(cfg)
		if rec, err = s.expandEnvRec(&cfg); err != nil {
			badRequest(w, err.Error())
			return
		}
		shown = t.Restore(cfg)
		limits = s.filledLimits(limits)
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		badRequest(w, rec.Hide(err.Error()))
		return
	}

	id := "find-" + generateID()
	s.mu.Lock()
	if s.busyLocked(w) {
		s.mu.Unlock()
		return
	}
	s.findRunning = id
	s.mu.Unlock()

	shown = loadtest.RedactCredentials(loadtest.RedactProtocol(shown))
	url := loadtest.RedactURL(shown.URL)
	run := &FindRun{ID: id, Name: req.Name, CreatedAt: time.Now().UTC(), Status: "running", Rate: o.Start, Config: shown,
		Result: find.Result{URL: url, SLO: slo.Spec(checks), Start: o.Start, Max: o.Max, Precision: o.Precision,
			StepSeconds: cfg.DurationSeconds, WarmupSec: cfg.WarmupSeconds, Steps: []find.Step{}}}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.runs[id], a.cancel = run, cancel
	a.order = append(a.order, id)
	a.mu.Unlock()

	redact := func(fr models.FinalResult) models.FinalResult {
		fr.Test.Config = loadtest.RedactCredentials(loadtest.RedactProtocol(fr.Test.Config))
		return fr
	}
	inner := find.EngineProbe(cfg, limits, nil, redact)
	probe := func(ctx context.Context, rate int) (models.FinalResult, error) {
		a.mu.Lock()
		run.Rate = rate
		a.mu.Unlock()
		return inner(ctx, rate)
	}
	go func() {
		defer cancel()
		res := find.Search(ctx, o, probe, func(st find.Step) {
			a.mu.Lock()
			run.Result.Steps = append(run.Result.Steps, st)
			a.mu.Unlock()
		})
		res.URL, res.StepSeconds, res.WarmupSec = url, cfg.DurationSeconds, cfg.WarmupSeconds
		res.Caveats = find.Caveats(res)
		if v := buildinfo.Current().Version; res.Environment != nil && (res.Environment.BrenchVersion == "" || res.Environment.BrenchVersion == "dev") && v != "" {
			env := *res.Environment
			env.BrenchVersion = v
			res.Environment = &env
		}
		a.mu.Lock()
		run.Result, run.Status, run.Rate = res, res.Status, 0
		a.cancel = nil
		for len(a.order) > maxFindHistory {
			delete(a.runs, a.order[0])
			a.order = a.order[1:]
		}
		a.persistLocked()
		a.mu.Unlock()
		s.mu.Lock()
		if s.findRunning == id {
			s.findRunning = ""
		}
		s.mu.Unlock()
		slog.Info("find finished", "id", id, "status", res.Status, "sustains", res.Sustains, "steps", len(res.Steps))
	}()
	slog.Info("find started", "id", id, "url", url, "slo", run.Result.SLO, "start", o.Start, "max", o.Max)
	writeJSON(w, http.StatusAccepted, map[string]string{"id": id, "status": "running"})
}

func (a *findAPI) handleSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/find/"), "/")
	id, action, _ := strings.Cut(rest, "/")
	a.mu.Lock()
	run, ok := a.runs[id]
	var cp FindRun
	if ok {
		cp = *run
		cp.Result.Steps = append([]find.Step(nil), run.Result.Steps...)
	}
	a.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "find search not found"})
		return
	}
	switch {
	case action == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, cp)
	case action == "stop" && r.Method == http.MethodPost:
		a.mu.Lock()
		stopping := run.Status == "running" && a.cancel != nil
		if stopping {
			a.cancel()
		}
		status := run.Status
		a.mu.Unlock()
		if !stopping { // already over: say how it ended, not "stopping"
			writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": status})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"id": id, "status": "stopping"})
	default:
		route(w, r, action, map[string][]string{"": {http.MethodGet}, "stop": {http.MethodPost}})
	}
}
