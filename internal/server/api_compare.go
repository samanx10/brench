package server

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// compareState holds `brench vs` comparisons started from the API. The zero
// value is ready; the store opens on first use.
type compareState struct {
	once    sync.Once
	store   *compare.Store
	mu      sync.Mutex
	runners map[string]*compare.Runner // running, or finished but not yet saved
	active  *compare.Runner            // guarded by Server.mu, like Server.current
}

func (s *Server) compares() *compareState {
	c := &s.cmp
	c.once.Do(func() {
		st, err := compare.OpenStore(compare.StorePathFor(s.config.StorePath), s.config.MaxHistory)
		if err != nil {
			slog.Error("comparison store init failed, keeping comparisons in memory", "err", err)
			st, _ = compare.OpenStore("", s.config.MaxHistory)
		}
		c.store = st
		c.runners = map[string]*compare.Runner{}
	})
	return c
}

// activeCompareLocked returns the id of a running comparison, or "". Caller holds s.mu.
func (s *Server) activeCompareLocked() string {
	if a := s.cmp.active; a != nil {
		select {
		case <-a.Done():
		default:
			return a.ID()
		}
	}
	return ""
}

func (s *Server) registerCompareRoutes() {
	s.mux.HandleFunc("/api/compare", s.handleCompare)
	s.mux.HandleFunc("/api/compare/", s.handleCompareByID)
	s.mux.HandleFunc("/ws/compare/", s.handleCompareWS)
}

// GET /api/compare lists, POST /api/compare starts a comparison.
func (s *Server) handleCompare(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleListCompares(w, r)
	case http.MethodPost:
		s.handleCreateCompare(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (s *Server) handleCreateCompare(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !s.allowCreate(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit: max 10 tests per minute per IP"})
		return
	}
	var cfg models.VsConfig
	// load settings go in "base": a top-level "requestsPerSecond" was
	// dropped and the comparison ran closed-loop
	if err := decodeStart(w, r, &cfg, map[string]any{"base": models.TestConfig{}}); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	b := &cfg.Base
	if err := s.refuseEnv(cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := compare.CheckRounds(cfg.Rounds, cfg.UntilConfident); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	b.Headers = sanitizeHeaders(b.Headers)
	if b.Method == "" {
		b.Method = "GET"
	}
	b.Method = strings.ToUpper(b.Method)
	if b.TimeoutSeconds == 0 {
		b.TimeoutSeconds = s.limits.DefaultTimeoutSeconds
	}
	if b.Workers == 0 {
		b.Workers = 10
		defaultMaxInFlight(b, s.limits)
	}
	if err := loadtest.CheckRemoteConfig(cfg.Base); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	id := "cmp-" + generateID()
	runner, err := compare.New(id, cfg, s.runLimits())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	cs := s.compares()

	// One active run at a time, shared with single tests.
	s.mu.Lock()
	if s.current != nil {
		if st := s.current.Status(); s.testStarting || st == models.StatusRunning || st == models.StatusStarting || st == models.StatusStopping {
			s.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]string{"error": "a test is already running", "activeTestId": s.current.ID()})
			return
		}
	}
	if s.drainingLocked() {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": errDraining})
		return
	}
	if busy := s.activeCompareLocked(); busy != "" {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "another comparison is already running", "activeCompareId": busy})
		return
	}
	if s.findRunning != "" {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a find search is running", "activeFindId": s.findRunning})
		return
	}
	cs.active = runner
	s.mu.Unlock()

	cs.mu.Lock()
	cs.runners[id] = runner
	cs.mu.Unlock()
	runner.Start(context.Background())
	go func() {
		runner.Wait()
		res := compare.Redact(runner.Result())
		cs.mu.Lock()
		_, live := cs.runners[id]
		if live { // not deleted while running
			if err := cs.store.Save(res); err != nil {
				slog.Error("saving comparison failed", "id", id, "err", err)
			}
			delete(cs.runners, id)
		}
		cs.mu.Unlock()
		slog.Info("comparison finished", "id", id, "status", res.Status, "winner", res.Winner)
	}()

	norm := runner.Config()
	slog.Info("comparison created", "id", id, "rounds", norm.Rounds, "roundSeconds", norm.RoundSeconds, "ip", ip)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":     id,
		"status": runner.Status(),
		"config": compare.Redact(models.Comparison{Config: norm}).Config,
	})
}

func sanitizeHeaders(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		switch strings.ToLower(k) {
		case "content-length", "host", "connection":
			continue
		}
		out[k] = v
	}
	return out
}

// listItem drops the merged histograms: the list is for history views.
func listItem(c models.Comparison) models.Comparison {
	c.A.Result.Histogram, c.B.Result.Histogram = nil, nil
	return c
}

func (s *Server) handleListCompares(w http.ResponseWriter, r *http.Request) {
	limit, offset := 50, 0
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = min(n, maxListLimit)
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && n > 0 {
		offset = n
	}
	cs := s.compares()
	cs.mu.Lock()
	var live []models.Comparison
	for _, rn := range cs.runners {
		live = append(live, compare.Redact(rn.Result()))
	}
	cs.mu.Unlock()
	stored, total := cs.store.List(limit, offset)
	list := make([]models.Comparison, 0, len(live)+len(stored))
	if offset == 0 {
		list = append(list, live...)
	}
	list = append(list, stored...)
	if len(list) > limit {
		list = list[:limit]
	}
	for i := range list {
		list[i] = listItem(compare.Redact(list[i])) // stored before redaction covered the targets
	}
	writeJSON(w, http.StatusOK, map[string]any{"comparisons": list, "total": total + len(live), "limit": limit, "offset": offset})
}

// lookupCompare returns a live runner (if running) and the current comparison.
func (s *Server) lookupCompare(id string) (*compare.Runner, models.Comparison, bool) {
	cs := s.compares()
	cs.mu.Lock()
	rn, ok := cs.runners[id]
	cs.mu.Unlock()
	if ok {
		return rn, compare.Redact(rn.Result()), true
	}
	c, ok := cs.store.Get(id)
	return nil, compare.Redact(c), ok // old history may predate today's redaction
}

// GET /api/compare/{id}, GET /api/compare/{id}/report.html[?download=1],
// GET /api/compare/{id}/csv[?kind=metrics|rounds], POST /api/compare/{id}/stop,
// DELETE /api/compare/{id}. The report and CSV read the redacted comparison
// (lookupCompare), like the JSON.
func (s *Server) handleCompareByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/compare/"), "/")
	id, action, _ := strings.Cut(rest, "/")
	if id == "" {
		http.Error(w, "comparison id required", http.StatusBadRequest)
		return
	}
	rn, c, ok := s.lookupCompare(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "comparison not found"})
		return
	}
	switch {
	case action == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, c)
	case action == "report.html" && r.Method == http.MethodGet:
		serveCompareReportHTML(w, r, c)
	case action == "csv" && r.Method == http.MethodGet:
		serveCompareCSV(w, r, c)
	case action == "stop" && r.Method == http.MethodPost:
		if rn != nil {
			rn.Stop()
		}
		writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": statusOf(rn, c)})
	case action == "" && r.Method == http.MethodDelete:
		cs := s.compares()
		if rn != nil {
			cs.mu.Lock()
			delete(cs.runners, id) // the finish goroutine will not save it
			cs.mu.Unlock()
			rn.Stop()
		}
		if err := cs.store.Delete(id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		route(w, r, action, map[string][]string{"": {http.MethodGet, http.MethodDelete}, "report.html": {http.MethodGet}, "csv": {http.MethodGet}, "stop": {http.MethodPost}})
	}
}

func statusOf(rn *compare.Runner, c models.Comparison) string {
	if rn != nil {
		return rn.Status()
	}
	return c.Status
}

// compareMessage is one WebSocket frame: progress every 500 ms while running,
// then one "result" frame with the full comparison, then the socket closes.
type compareMessage struct {
	Type       string             `json:"type"` // "progress" or "result"
	Progress   *compare.Progress  `json:"progress,omitempty"`
	Comparison *models.Comparison `json:"comparison,omitempty"`
}

// WS /ws/compare/{id}
func (s *Server) handleCompareWS(w http.ResponseWriter, r *http.Request) {
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/ws/compare/"), "/")
	rn, c, ok := s.lookupCompare(id)
	if !ok {
		http.Error(w, "comparison not found", http.StatusNotFound)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Warn("websocket upgrade failed", "err", err)
		return
	}
	defer conn.Close()
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			if _, _, err := conn.NextReader(); err != nil {
				return
			}
		}
	}()
	send := func(m compareMessage) bool {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteJSON(m) == nil
	}
	if rn != nil {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
	loop:
		for {
			p := rn.Progress()
			if !send(compareMessage{Type: "progress", Progress: &p}) {
				return
			}
			select {
			case <-closed:
				return
			case <-rn.Done():
				break loop
			case <-tick.C:
			}
		}
		c = compare.Redact(rn.Result())
	}
	send(compareMessage{Type: "result", Comparison: &c})
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"), time.Now().Add(time.Second))
}
