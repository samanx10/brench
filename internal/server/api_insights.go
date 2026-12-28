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

func (s *Server) handleInsights(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use POST with a result JSON body"})
		return
	}
	var raw json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInsightsBody)).Decode(&raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be a brench result (FinalResult JSON): " + err.Error()})
		return
	}
	// An LLM run or a comparison decodes as an empty FinalResult and would
	// read "no requests completed": refuse it instead (each has its own
	// verdict field).
	var probe struct {
		Levels json.RawMessage `json:"levels"`
		A      json.RawMessage `json:"a"`
	}
	_ = json.Unmarshal(raw, &probe)
	if (len(probe.Levels) > 0 && probe.Levels[0] == '[') || (len(probe.A) > 0 && probe.A[0] == '{') {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body is an LLM run or a comparison: insights read a run result (FinalResult JSON); read the body's own verdict instead"})
		return
	}
	var fr models.FinalResult
	if err := json.Unmarshal(raw, &fr); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be a brench result (FinalResult JSON): " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, insights.Analyze(fr))
}
