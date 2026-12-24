package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/models"
)

// The share SVGs render from the real /api/compare/{id} and /api/llm/{id}
// responses for stored comparisons and llm runs.
func TestShareSVGsForStoredComparisonAndLLM(t *testing.T) {
	dir := t.TempDir()
	lat := func(p float64) models.LatencyStats {
		return models.LatencyStats{Count: 100, Min: p / 4, Avg: p / 2, P50: p / 2, P90: p, P95: p, P99: p, Max: p * 2}
	}
	side := func(label string, p float64) models.VsSide {
		return models.VsSide{Label: label, Target: "http://127.0.0.1:1/" + label,
			Result: models.FinalResult{SchemaVersion: models.SchemaVersion, Latency: lat(p), Throughput: 100, SuccessRate: 100}}
	}
	cmp := models.Comparison{SchemaVersion: models.SchemaVersion, ID: "cmp-stored", CreatedAt: time.Now().UTC(), Status: models.StatusCompleted,
		Config: models.VsConfig{LabelA: "fast", LabelB: "slow", Rounds: 6, RoundSeconds: 10},
		A:      side("fast", 10), B: side("slow", 30),
		Metrics: []models.VsMetric{{Name: "p99", Unit: "ms", LowerIsBetter: true, A: 10, B: 30, Ratio: 3, CILow: 2.5, CIHigh: 3.5, P: 0.002, Significant: true, Better: "a"}},
		Verdict: "fast is 3x faster than slow at p99", Winner: "a"}
	st, err := compare.OpenStore(compare.StorePathFor(filepath.Join(dir, "runs.json")), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(cmp); err != nil {
		t.Fatal(err)
	}
	run := models.LLMRun{SchemaVersion: models.SchemaVersion, ID: "llm-stored", CreatedAt: time.Now().UTC(), Status: models.StatusCompleted,
		Config:  models.LLMConfig{BaseURL: "http://127.0.0.1:1/v1", Model: "m", Concurrency: []int{1, 4}},
		Levels:  []models.LLMLevel{{Concurrency: 1, Requests: 10, TTFT: lat(100), ITL: lat(10), E2E: lat(500), OutputTokensPerSec: 80}, {Concurrency: 4, Requests: 10, TTFT: lat(120), ITL: lat(12), E2E: lat(600), OutputTokensPerSec: 300}},
		Verdict: "Throughput keeps scaling"}
	b, _ := json.Marshal([]models.LLMRun{run})
	if err := os.WriteFile(filepath.Join(dir, "llm-runs.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	h := llmTestServer(t, true, dir)
	for _, base := range []string{"/api/compare/cmp-stored", "/api/llm/llm-stored"} {
		if code, body := do(t, h, "GET", base, ""); code != 200 {
			t.Fatalf("GET %s = %d %s", base, code, body)
		}
		for _, asset := range []string{"poster.svg", "og.svg", "badge.svg", "og.svg?theme=light"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", base+"/"+asset, nil))
			if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/svg+xml") || !strings.Contains(rec.Body.String(), "<svg") {
				t.Errorf("GET %s/%s = %d %q %.120s", base, asset, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
			}
		}
	}
	if code, _ := do(t, h, "GET", "/api/compare/missing/poster.svg", ""); code != 404 {
		t.Errorf("missing comparison poster = %d", code)
	}
}

func TestHealthAndMetricsUseBrenchNames(t *testing.T) {
	h := llmTestServer(t, false, t.TempDir())
	if code, body := do(t, h, "GET", "/health", ""); code != 200 || !strings.Contains(string(body), `"service":"brench"`) {
		t.Errorf("/health = %d %s", code, body)
	}
	if _, body := do(t, h, "GET", "/metrics", ""); strings.Contains(string(body), "api_benchmark") {
		t.Errorf("/metrics still uses api_benchmark names:\n%s", body)
	}
}
