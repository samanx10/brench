package server

import (
	"encoding/json"
	"net/http"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
)

// The reading of a result (findings, trust, next step) comes from
// internal/insights for every surface: the terminal and Markdown reports,
// the HTML report, MCP's explain_result and the web UI. The web UI never
// computes its own; it renders what these endpoints return.
//
//	GET  /api/tests/{id}/results  the result, plus "insights" once it finished
//	WS   /ws/tests/{id}           the "final" frame's result carries it too
//	POST /api/insights            reads any result the UI holds (a sample
//	                              report, an imported file), body = FinalResult

// maxInsightsBody caps POST /api/insights: a long run's windows, samples and
// histogram stay well under it.
const maxInsightsBody = 16 << 20

// resultView is a FinalResult as the API serves it: the report schema
// unchanged, with the insights reading added beside it.
type resultView struct {
	models.FinalResult
	Insights *insights.Report `json:"insights,omitempty"`
}

// withInsights adds the reading to a finished result (a running one has no
// final numbers to read).
func withInsights(fr models.FinalResult) resultView {
	v := resultView{FinalResult: fr}
	switch fr.Test.Status {
	case models.StatusCompleted, models.StatusFailed, models.StatusCancelled:
		rep := insights.Analyze(fr)
		v.Insights = &rep
	}
	return v
}

func (s *Server) handleInsights(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use POST with a result JSON body"})
		return
	}
	var fr models.FinalResult
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInsightsBody)).Decode(&fr); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be a brench result (FinalResult JSON): " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, insights.Analyze(fr))
}
