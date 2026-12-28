package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/render"
)

// serveCSV answers GET /api/tests/{id}/csv?kind=windows|steps with the
// render CSV writers, the same ones brench run --csv and -o csv:steps use,
// so the web download and the CLI have identical columns. Like the other
// GETs it is readable cross-origin only where --cors allows it.
func serveCSV(w http.ResponseWriter, r *http.Request, fr models.FinalResult) {
	kind := r.URL.Query().Get("kind")
	if kind == "" {
		kind = render.CSVWindows
	}
	if !slices.Contains(render.CSVTables, kind) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("unknown CSV kind %q: use windows or steps", kind)})
		return
	}
	var buf bytes.Buffer
	if err := render.RunCSV(&buf, fr, kind); err != nil {
		if errors.Is(err, render.ErrNoCSVData) {
			msg := "this run has no per-second windows (it failed before measuring, or an older brench saved it)"
			if kind == render.CSVSteps {
				msg = "this run has no steps: steps CSV is for scenario runs"
			}
			writeJSON(w, http.StatusNotFound, map[string]string{"error": msg})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "csv render failed"})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", attachment("brench-"+runFileName(fr)+"-"+kind+".csv"))
	_, _ = w.Write(buf.Bytes())
}

// Results the server does not hold (a sample report, an opened JSON file, a
// run from another machine) are posted back in full so the web UI can offer
// the same downloads for them as for saved runs:
//
//	POST /api/csv?kind=windows|steps   body = FinalResult (an LLMRun: its levels; a Comparison: ?kind=metrics|rounds), answers the CSV
//	POST /api/report.html              body = FinalResult, LLMRun or Comparison, answers the HTML report
//
// Both go through the same writers as the GET routes and the CLI, redact the
// config like history does, and, like every write, refuse other origins.
type postedBody struct {
	run *models.FinalResult
	llm *models.LLMRun
	cmp *models.Comparison
}

func (s *Server) postedResult(w http.ResponseWriter, r *http.Request) (postedBody, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use POST with a result JSON body"})
		return postedBody{}, false
	}
	var raw json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInsightsBody)).Decode(&raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be a brench result (FinalResult or LLMRun JSON): " + err.Error()})
		return postedBody{}, false
	}
	// an LLM run is the result with a "levels" list
	var probe struct {
		Levels json.RawMessage `json:"levels"`
	}
	_ = json.Unmarshal(raw, &probe)
	if len(probe.Levels) > 0 && probe.Levels[0] == '[' {
		var run models.LLMRun
		if err := json.Unmarshal(raw, &run); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be a brench LLM run: " + err.Error()})
			return postedBody{}, false
		}
		run = redactLLM(run)
		return postedBody{llm: &run}, true
	}
	// a comparison is the result with sides "a" and "b" and a "metrics" list
	var cprobe struct {
		A       json.RawMessage `json:"a"`
		Metrics json.RawMessage `json:"metrics"`
	}
	_ = json.Unmarshal(raw, &cprobe)
	if len(cprobe.A) > 0 && cprobe.A[0] == '{' && len(cprobe.Metrics) > 0 && cprobe.Metrics[0] == '[' {
		var c models.Comparison
		if err := json.Unmarshal(raw, &c); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be a brench comparison: " + err.Error()})
			return postedBody{}, false
		}
		c = compare.Redact(c)
		return postedBody{cmp: &c}, true
	}
	var fr models.FinalResult
	if err := json.Unmarshal(raw, &fr); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be a brench result (FinalResult JSON): " + err.Error()})
		return postedBody{}, false
	}
	fr.Test.Config = loadtest.RedactCredentials(fr.Test.Config)
	return postedBody{run: &fr}, true
}

// redactLLM hides credentials in an LLM run's endpoint (user info, secret
// query parameters); reports show its host only.
func redactLLM(run models.LLMRun) models.LLMRun {
	run.Config.BaseURL = loadtest.RedactURL(run.Config.BaseURL)
	return run
}

func (s *Server) handlePostCSV(w http.ResponseWriter, r *http.Request) {
	if b, ok := s.postedResult(w, r); ok {
		if b.llm != nil {
			serveLLMCSV(w, r, *b.llm)
			return
		}
		if b.cmp != nil {
			serveCompareCSV(w, r, *b.cmp)
			return
		}
		serveCSV(w, r, *b.run)
	}
}

func (s *Server) handlePostReport(w http.ResponseWriter, r *http.Request) {
	if b, ok := s.postedResult(w, r); ok {
		if b.llm != nil {
			serveLLMReportHTML(w, r, *b.llm)
			return
		}
		if b.cmp != nil {
			serveCompareReportHTML(w, r, *b.cmp)
			return
		}
		s.serveReportHTML(w, r, *b.run)
	}
}

// serveLLMCSV answers an LLM run's levels as CSV (render.LLMLevelsCSV).
func serveLLMCSV(w http.ResponseWriter, r *http.Request, run models.LLMRun) {
	// one table: no kind, or "levels"; anything else is refused like the
	// unknown kind of a run or a comparison
	if k := r.URL.Query().Get("kind"); k != "" && k != "levels" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("unknown CSV kind %q: an LLM run has one table, levels", k)})
		return
	}
	var buf bytes.Buffer
	if err := render.LLMLevelsCSV(&buf, run); err != nil {
		if errors.Is(err, render.ErrNoCSVData) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "this LLM run has no finished levels"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "csv render failed"})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", attachment("brench-llm-"+llmFileName(run)+".csv"))
	_, _ = w.Write(buf.Bytes())
}

// serveLLMReportHTML answers an LLM run's HTML report (RenderLLMReport),
// with the run report's headers.
func serveLLMReportHTML(w http.ResponseWriter, r *http.Request, run models.LLMRun) {
	var buf bytes.Buffer
	if err := RenderLLMReport(&buf, run); err != nil {
		http.Error(w, "report render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", attachment("brench-llm-"+llmFileName(run)+".html"))
	}
	_, _ = w.Write(buf.Bytes())
}

// attachment is a Content-Disposition for a download named name (already
// made safe by safeFileName).
func attachment(name string) string {
	return `attachment; filename="` + name + `"`
}

// safeFileName makes a name safe for a file name with the same rule as
// safeFileName in web/js/util.js, so a GET download and the web UI's own
// name agree (TestFileNameRuleMatchesWeb runs both on the same cases): runs
// of anything but ASCII letters, digits, '.', '_' and '-' become one '-',
// the result is cut to 60 characters, then dashes and dots at either end go;
// "run" when nothing is left.
func safeFileName(s string) string {
	var b strings.Builder
	run := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
			run = false
			continue
		}
		if !run {
			b.WriteByte('-')
		}
		run = true
	}
	out := b.String() // ASCII only now
	if len(out) > 60 {
		out = out[:60]
	}
	if out = strings.Trim(out, "-."); out == "" {
		return "run"
	}
	return out
}

// firstSet is the first non-empty string (JavaScript's a || b || c).
func firstSet(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// runFileName names a run's downloads like the web UI (report.js
// exportItems): its name, else its id.
func runFileName(fr models.FinalResult) string {
	return safeFileName(firstSet(fr.Test.Config.Name, fr.Test.ID, "result"))
}

// llmFileName names an LLM run's downloads like the web UI (llm.js
// llmExportItems): its name, else the model, else its id.
func llmFileName(run models.LLMRun) string {
	return safeFileName(firstSet(run.Name, run.Config.Model, run.ID, "llm"))
}
