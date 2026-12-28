package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
	"github.com/samanx10/brench/internal/trend"
)

// Trends read the history as series (internal/trend):
//
//	GET /api/trends                       the targets: {kind, version, targets: [trend.Group]}
//	GET /api/trends?target=T[&metric=p99][&last=20]
//	                                      one target's trend (trend.Trend); T is a
//	                                      target as listed or its URL; name=N picks
//	                                      the runs labelled N instead
//	GET /api/trends/compare?a=ID&b=ID     run b against run a with the baseline
//	                                      test (models.BaselineComparison)
//
// Read-only GETs under the same Host and origin rules as every route;
// targets are redacted like history (credentials in the URL never appear).

func (s *Server) registerTrendRoutes() {
	s.mux.HandleFunc("/api/trends", s.handleTrends)
	s.mux.HandleFunc("/api/trends/compare", s.handleTrendCompare)
}

// historyRuns is every stored run (none without a store).
func (s *Server) historyRuns() []models.FinalResult {
	if s.store == nil {
		return nil
	}
	return store.All(s.store)
}

// withInsights adds the reading to a finished result, with the history for
// the trend rule.
func (s *Server) withInsights(fr models.FinalResult) resultView {
	v := resultView{FinalResult: fr}
	switch fr.Test.Status {
	case models.StatusCompleted, models.StatusFailed, models.StatusCancelled:
		rep := insights.AnalyzeWith(fr, insights.Extra{History: s.historyRuns()})
		v.Insights = &rep
	}
	return v
}

func (s *Server) handleTrends(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, http.MethodGet, http.MethodHead)
		return
	}
	q := r.URL.Query()
	runs := s.historyRuns()
	target, name := q.Get("target"), q.Get("name")
	if target == "" && name == "" {
		groups := trend.Groups(runs)
		if groups == nil {
			groups = []trend.Group{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"kind": "brench.trend.targets", "version": trend.Version, "targets": groups})
		return
	}
	metric, err := trend.ParseMetric(q.Get("metric"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	last := trend.DefaultLast
	if v := q.Get("last"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > trend.MaxLast {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "last must be between 1 and " + strconv.Itoa(trend.MaxLast)})
			return
		}
		last = n
	}
	tr, err := trend.Build(runs, trend.Selector{Target: target, Name: name}, trend.Options{Metric: metric, Last: last})
	if errors.Is(err, trend.ErrNoRuns) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, tr)
}

func (s *Server) handleTrendCompare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, http.MethodGet, http.MethodHead)
		return
	}
	if s.store == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no history"})
		return
	}
	q := r.URL.Query()
	idA, idB := q.Get("a"), q.Get("b")
	if idA == "" || idB == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "give two saved runs: a=ID&b=ID"})
		return
	}
	a, okA := s.store.Get(idA)
	b, okB := s.store.Get(idB)
	if !okA || !okB {
		missing := idA
		if okA {
			missing = idB
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no saved run " + strconv.Quote(missing) + ": give two saved runs, a=ID&b=ID"})
		return
	}
	if a.Test.Status != models.StatusCompleted || b.Test.Status != models.StatusCompleted {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "both runs must have completed"})
		return
	}
	a.Test.Config = loadtest.RedactCredentials(a.Test.Config)
	b.Test.Config = loadtest.RedactCredentials(b.Test.Config)
	src := "run " + trend.ShortID(a.Test.ID) + " (" + a.Test.CreatedAt.Format("2 Jan 15:04") + ")"
	cmp := baseline.Compare([]models.FinalResult{a}, b, baseline.Options{Source: src})
	writeJSON(w, http.StatusOK, cmp)
}
