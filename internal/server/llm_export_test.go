package server

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/render"
)

func llmExportRun() models.LLMRun {
	return models.LLMRun{SchemaVersion: 2, ID: "llm-x1", Name: "laptop sweep", Status: models.StatusCompleted, CreatedAt: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC),
		Config: models.LLMConfig{BaseURL: "http://u:sekrit@127.0.0.1:11434/v1?api_key=sekrit", Model: "llama3.2", Prompt: "my private prompt", MaxTokens: 64, Concurrency: []int{1, 4}, DurationSeconds: 10, TimeoutSeconds: 60},
		Levels: []models.LLMLevel{
			{Concurrency: 1, Requests: 5, TTFT: models.LatencyStats{P50: 201, P99: 203}, ITL: models.LatencyStats{P50: 20, P99: 28}, OutputTokensPerSec: 36, PerStreamTokensPerSec: models.LatencyStats{P50: 50}},
			{Concurrency: 4, Requests: 20, Failed: 2, TTFT: models.LatencyStats{P50: 205, P99: 240}, ITL: models.LatencyStats{P50: 21, P99: 30}, OutputTokensPerSec: 140, PerStreamTokensPerSec: models.LatencyStats{P50: 48},
				Errors: map[string]int64{"timeout": 1}, StatusCodes: map[int]int64{200: 19, 503: 1}},
		},
		Verdict: "At concurrency 1: TTFT p50 201 ms.",
	}
}

// An LLM run has an HTML report and a CSV, by id and posted back, through
// one renderer each; the endpoint shows its host only and no credential,
// prompt text or other origin gets through.
func TestLLMReportAndCSV(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal([]models.LLMRun{llmExportRun()})
	if err := os.WriteFile(filepath.Join(dir, "llm-runs.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	h := llmTestServer(t, true, dir)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	post := func(path string, body []byte, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	one, _ := json.Marshal(llmExportRun())

	for name, w := range map[string]*httptest.ResponseRecorder{"get": get("/api/llm/llm-x1/report.html?download=1"), "post": post("/api/report.html?download=1", one, "")} {
		body := w.Body.String()
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || w.Header().Get("Content-Security-Policy") == "" ||
			!strings.Contains(w.Header().Get("Content-Disposition"), "brench-llm-laptop-sweep.html") {
			t.Fatalf("%s report: %d %v", name, w.Code, w.Header())
		}
		for _, want := range []string{"laptop sweep", "127.0.0.1:11434", "At concurrency 1", "Why some streams failed", "HTTP 503", "timeout", "<svg", "custom prompt (17 characters)"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s report lacks %q", name, want)
			}
		}
		for _, bad := range []string{"sekrit", "my private prompt", "<script"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s report contains %q", name, bad)
			}
		}
	}

	var want bytes.Buffer
	_ = render.LLMLevelsCSV(&want, llmExportRun())
	// an unknown kind is refused as for runs and comparisons; "levels" is the table
	for name, w := range map[string]*httptest.ResponseRecorder{"get": get("/api/llm/llm-x1/csv?kind=steps"), "post": post("/api/csv?kind=windows", one, "")} {
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "one table, levels") {
			t.Errorf("%s unknown kind: %d %s", name, w.Code, w.Body.String())
		}
	}
	for name, w := range map[string]*httptest.ResponseRecorder{"get": get("/api/llm/llm-x1/csv"), "post": post("/api/csv", one, ""), "levels": post("/api/csv?kind=levels", one, "")} {
		if w.Code != 200 || w.Body.String() != want.String() || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
			t.Fatalf("%s csv: %d %q", name, w.Code, w.Body.String())
		}
		if rows, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll(); err != nil || len(rows) != 3 {
			t.Errorf("%s csv rows: %v %v", name, rows, err)
		}
	}

	// all failed: reasons, no charts
	allFail := llmExportRun()
	allFail.Levels = []models.LLMLevel{{Concurrency: 1, Requests: 9, Failed: 9, Errors: map[string]int64{"connection refused": 9}}}
	af, _ := json.Marshal(allFail)
	if w := post("/api/report.html", af, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Why every stream failed") || strings.Contains(w.Body.String(), "<svg") {
		t.Errorf("all failed report: %d", w.Code)
	}
	empty := llmExportRun()
	empty.Levels = []models.LLMLevel{}
	eb, _ := json.Marshal(empty)
	if w := post("/api/csv", eb, ""); w.Code != http.StatusNotFound {
		t.Errorf("empty levels csv: %d", w.Code)
	}
	if w := post("/api/report.html", one, "https://evil.example"); w.Code != http.StatusForbidden {
		t.Errorf("cross-origin: %d", w.Code)
	}
	if w := get("/api/llm/nope/report.html"); w.Code != http.StatusNotFound {
		t.Errorf("unknown run: %d", w.Code)
	}
}
