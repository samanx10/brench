package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
)

// A run created through the API with an slo comes back with the slo outcome
// and the insights reading, both on /results and on the WebSocket's final
// frame; the web UI renders these instead of computing its own.
func TestAPIRunCarriesSLOAndInsights(t *testing.T) {
	s := newTestServer()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	body := `{"url":"` + ts.URL + `/demo","method":"GET","executor":"constant-rate","requestsPerSecond":50,"durationSeconds":1,"timeoutSeconds":5,"slo":"p99<0.001ms,error-rate<1%"}`
	r, err := http.Post(ts.URL+"/api/tests", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var created struct{ ID string }
	_ = json.NewDecoder(r.Body).Decode(&created)
	r.Body.Close()
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d", r.StatusCode)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		res, err := http.Get(ts.URL + "/api/tests/" + created.ID + "/results")
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			models.FinalResult
			Insights *insights.Report `json:"insights"`
		}
		_ = json.NewDecoder(res.Body).Decode(&got)
		res.Body.Close()
		if got.Test.Status != models.StatusCompleted {
			if got.Insights != nil {
				t.Fatal("a running test has insights")
			}
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if got.SLO == nil || got.SLO.Pass || len(got.SLO.Checks) != 2 {
			t.Fatalf("slo = %+v, want two checks, p99 missed", got.SLO)
		}
		if got.Insights == nil || len(got.Insights.Findings) == 0 || got.Insights.Findings[0].ID != "slo" {
			t.Fatalf("insights = %+v, want the slo finding first", got.Insights)
		}
		if got.Insights.Verdict == "" || got.Insights.Trust == "" {
			t.Fatalf("insights lacks verdict or trust: %+v", got.Insights)
		}
		return
	}
	t.Fatal("run did not finish")
}

func TestAPIRefusesABadSLO(t *testing.T) {
	s := newTestServer()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/tests",
		strings.NewReader(`{"url":"http://127.0.0.1:1/","durationSeconds":1,"workers":1,"slo":"p99<fast"}`)))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "slo") {
		t.Fatalf("bad slo: %d %s", w.Code, w.Body.String())
	}
}

func TestPostInsightsReadsAnyResult(t *testing.T) {
	s := newTestServer()
	fr := models.FinalResult{SchemaVersion: 2, Throughput: 100, SuccessRate: 50, DurationSec: 30,
		Test:        models.Test{ID: "x", Status: models.StatusCompleted, Config: models.TestConfig{URL: "https://api.example.com/", Workers: 4}},
		Metrics:     models.MetricsSnapshot{TotalRequests: 3000, FailedRequests: 1500},
		Latency:     models.LatencyStats{Count: 3000, P50: 2, P99: 5},
		StatusCodes: map[int]int64{200: 1500, 503: 1500},
	}
	b, _ := json.Marshal(fr)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/insights", bytes.NewReader(b)))
	if w.Code != http.StatusOK {
		t.Fatalf("insights: %d %s", w.Code, w.Body.String())
	}
	var rep insights.Report
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Trust != insights.TrustLow || len(rep.Findings) == 0 || rep.Findings[0].ID != "errors" {
		t.Fatalf("report = %+v, want low trust led by errors", rep)
	}

	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/insights", strings.NewReader("not json")))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad body: %d", w.Code)
	}
	// an LLM run or a comparison is not read as an empty run ("no requests")
	for _, body := range []string{`{"id":"llm-1","status":"completed","levels":[{"concurrency":1,"requests":5}]}`, `{"id":"cmp-1","a":{"label":"A"},"b":{"label":"B"},"metrics":[]}`} {
		w = httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/insights", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "LLM run or a comparison") {
			t.Errorf("%.30s: %d %s", body, w.Code, w.Body.String())
		}
	}
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/insights", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", w.Code)
	}
	// like every write, a cross-origin POST is refused
	req := httptest.NewRequest(http.MethodPost, "/api/insights", bytes.NewReader(b))
	req.Header.Set("Origin", "https://evil.example")
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin: %d", w.Code)
	}
}
