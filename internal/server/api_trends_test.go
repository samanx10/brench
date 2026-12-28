package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// trendRun is a completed run on day d with p99 = 2p and 10 windows.
func trendRun(id string, d int, p float64) models.FinalResult {
	r := models.FinalResult{SchemaVersion: 2, Latency: models.LatencyStats{P50: p, P95: 1.5 * p, P99: 2 * p, Count: 10000},
		Throughput: 1000, SuccessRate: 100, Metrics: models.MetricsSnapshot{TotalRequests: 10000}}
	r.Test.ID, r.Test.Status = id, models.StatusCompleted
	r.Test.CreatedAt = time.Date(2026, 12, 10+d, 9, 0, 0, 0, time.UTC)
	r.Test.Config = models.TestConfig{Method: "GET", URL: "http://user:secret-pw@127.0.0.1:1/api?token=secret-tok", Workers: 10, DurationSeconds: 10,
		Headers: map[string]string{"Authorization": "Bearer secret-h"}}
	for i := 0; i < 10; i++ {
		j := 1 + float64(i%5-2)*0.01
		r.Intervals = append(r.Intervals, models.IntervalStat{T: float64(i + 1), Requests: 1000, RPS: 1000 * j,
			P50Ms: p * j, P95Ms: 1.5 * p * j, P99Ms: 2 * p * j})
	}
	return r
}

func trendServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer()
	for i, p := range []float64{10, 11, 12, 15} {
		if err := s.store.Save(trendRun("run-000"+string(rune('a'+i)), i, p)); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func get(t *testing.T, s *Server, path string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func TestTrendsAPI(t *testing.T) {
	s := trendServer(t)
	w := get(t, s, "/api/trends")
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("targets %d %s", w.Code, w.Body.String())
	}
	var list struct {
		Kind    string
		Targets []struct {
			Target string
			Runs   int
		}
	}
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if list.Kind != "brench.trend.targets" || len(list.Targets) != 1 || list.Targets[0].Runs != 4 {
		t.Fatalf("targets %+v", list)
	}
	w = get(t, s, "/api/trends?metric=p99&target="+url.QueryEscape(list.Targets[0].Target))
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("trend %d %s", w.Code, w.Body.String())
	}
	var tr struct {
		Kind, Reading string
		Streak        int
		Points        []struct{ ID, Status string }
	}
	_ = json.Unmarshal(w.Body.Bytes(), &tr)
	if tr.Kind != "brench.trend" || tr.Streak != 3 || len(tr.Points) != 4 || tr.Points[3].Status != "worse" || !strings.Contains(tr.Reading, "real slowdown") {
		t.Fatalf("trend %+v", tr)
	}
	// a bare URL without the login selects too
	if w := get(t, s, "/api/trends?target="+url.QueryEscape("http://127.0.0.1:1/api?token=x")); w.Code != 200 {
		t.Fatalf("by URL: %d %s", w.Code, w.Body.String())
	}
	for path, code := range map[string]int{
		"/api/trends?target=http://nope/":     404,
		"/api/trends?target=x&metric=p42":     400,
		"/api/trends?target=x&last=0":         400,
		"/api/trends/compare?a=run-000a&b=zz": 404,
		"/api/trends/compare?a=run-000a":      400,
		"/api/trends/compare":                 400,
	} {
		if w := get(t, s, path); w.Code != code {
			t.Errorf("%s: %d, want %d", path, w.Code, code)
		}
	}
	w = get(t, s, "/api/trends/compare?a=run-000c&b=run-000d")
	var cmp models.BaselineComparison
	_ = json.Unmarshal(w.Body.Bytes(), &cmp)
	if w.Code != 200 || len(cmp.Metrics) != 5 || cmp.Metrics[2].Name != "p99" || cmp.Metrics[2].Status != "worse" || !strings.HasPrefix(cmp.Source, "run run-000c") {
		t.Fatalf("compare %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("compare leaks: %s", w.Body.String())
	}
	// POST is not a trends method; a foreign Host is refused like any route
	req := httptest.NewRequest(http.MethodPost, "/api/trends", nil)
	rw := httptest.NewRecorder()
	s.Handler().ServeHTTP(rw, req)
	if rw.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", rw.Code)
	}
}

// A stored run that continues the streak carries the trend finding in its
// results; the first run does not.
func TestResultsCarryTheTrendFinding(t *testing.T) {
	s := trendServer(t)
	find := func(id string) string {
		w := get(t, s, "/api/tests/"+id+"/results")
		var v struct {
			Insights struct {
				Findings []struct{ ID, Severity, Title string }
			}
		}
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		for _, f := range v.Insights.Findings {
			if f.ID == "trend" {
				return f.Severity + ": " + f.Title
			}
		}
		return ""
	}
	if got := find("run-000d"); !strings.HasPrefix(got, "warning: p99 has risen 3 runs in a row") {
		t.Fatalf("latest run: %q", got)
	}
	if got := find("run-000a"); got != "" {
		t.Fatalf("first run: %q", got)
	}
}

// The HTML report of a stored run reads the history too.
func TestHTMLReportCarriesTheTrendFinding(t *testing.T) {
	s := trendServer(t)
	w := get(t, s, "/api/tests/run-000d/report.html")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "p99 has risen 3 runs in a row") {
		t.Fatalf("report %d lacks the trend finding", w.Code)
	}
	if strings.Contains(w.Body.String(), "secret") {
		t.Fatal("report leaks credentials")
	}
}
