package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/render"
)

// A result the server does not hold (a sample, an opened file) gets the same
// CSV and HTML report as a saved run, through the same writers, with the
// config redacted, and other origins are refused.
func TestPostedResultExports(t *testing.T) {
	s := newTestServer()
	fr := models.FinalResult{SchemaVersion: 2, DurationSec: 1,
		Test: models.Test{ID: "opened-1", Status: models.StatusCompleted, Config: models.TestConfig{
			URL: "https://u:pw@api.example.com/?api_key=sekrit", Workers: 2,
			Headers: map[string]string{"Authorization": "Bearer sekrit"},
		}},
		Metrics:   models.MetricsSnapshot{TotalRequests: 10},
		Latency:   models.LatencyStats{Count: 10, P50: 1.5, P99: 3},
		Intervals: []models.IntervalStat{{T: 1, Requests: 10, RPS: 10, OK: 9, Failed: 1, P50Ms: 1.5, P95Ms: 2, P99Ms: 3, MaxMs: 4}},
		Steps:     []models.StepStats{{Name: "login", Requests: 5}},
	}
	b, _ := json.Marshal(fr)
	send := func(path string, body []byte, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		return w
	}

	var want bytes.Buffer
	_ = render.WindowsCSV(&want, fr)
	if w := send("/api/csv", b, ""); w.Code != 200 || w.Body.String() != want.String() || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("windows: %d %q", w.Code, w.Body.String())
	}
	want.Reset()
	_ = render.StepsCSV(&want, fr)
	if w := send("/api/csv?kind=steps", b, ""); w.Code != 200 || w.Body.String() != want.String() {
		t.Fatalf("steps: %d %q", w.Code, w.Body.String())
	}
	if w := send("/api/csv?kind=nope", b, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("bad kind: %d", w.Code)
	}
	empty, _ := json.Marshal(models.FinalResult{SchemaVersion: 2, Test: models.Test{ID: "e"}})
	if w := send("/api/csv", empty, ""); w.Code != http.StatusNotFound {
		t.Fatalf("no windows: %d %s", w.Code, w.Body.String())
	}

	w := send("/api/report.html?download=1", b, "")
	body := w.Body.String()
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(body, "<html") ||
		!strings.Contains(w.Header().Get("Content-Disposition"), "brench-opened-1.html") || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("report: %d %v", w.Code, w.Header())
	}
	if strings.Contains(body, "sekrit") || strings.Contains(body, "u:pw") {
		t.Fatal("the posted report kept a credential")
	}

	for _, path := range []string{"/api/csv", "/api/report.html"} {
		if w := send(path, []byte("not json"), ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s bad body: %d", path, w.Code)
		}
		if w := send(path, b, "https://evil.example"); w.Code != http.StatusForbidden {
			t.Errorf("%s cross-origin: %d", path, w.Code)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s GET: %d", path, w.Code)
		}
	}
}
