package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/render"
)

func post(s *Server, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

// The API takes the safe client options and refuses file paths, an "env" proxy and
// (without --allow-private) resolve/connectTo entries that point inside.
func TestAPIClientOptionsRules(t *testing.T) {
	s := newTestServer()
	for _, tc := range []struct{ path, body, field string }{
		{"/api/tests", `{"url":"https://example.com/","workers":1,"durationSeconds":1,"tls":{"caFile":"C:/Users/me/ca.pem"}}`, "tls.caFile"},
		{"/api/tests", `{"url":"https://example.com/","workers":1,"durationSeconds":1,"tls":{"certFile":"/home/me/c.pem","keyFile":"/home/me/k.pem"}}`, "tls.certFile"},
		{"/api/tests", `{"url":"https://example.com/","workers":1,"durationSeconds":1,"connection":{"proxy":"env"}}`, "connection.proxy"},
		{"/api/compare", `{"targetA":"https://a.example/","targetB":"https://b.example/","base":{"tls":{"keyFile":"/k.pem"}}}`, "tls.keyFile"},
		{"/api/compare", `{"targetA":"https://a.example/","targetB":"https://b.example/","base":{"connection":{"proxy":"env"}}}`, "connection.proxy"},
	} {
		w := post(s, tc.path, tc.body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.field) || strings.Contains(w.Body.String(), "u:p") {
			t.Errorf("%s %s: %d %s, want 400 naming %s", tc.path, tc.field, w.Code, w.Body.String(), tc.field)
		}
	}

	strict := New(models.DefaultLimits(), nil) // no --allow-private
	for _, body := range []string{
		`{"url":"https://203.0.113.7/","workers":1,"durationSeconds":1,"connection":{"resolve":["203.0.113.7:443:127.0.0.1"]}}`,
		`{"url":"https://203.0.113.7/","workers":1,"durationSeconds":1,"connection":{"connectTo":["203.0.113.7:443:10.0.0.1:443"]}}`,
	} {
		if w := post(strict, "/api/tests", body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "private") {
			t.Errorf("%s: %d %s, want a private-address refusal", body, w.Code, w.Body.String())
		}
	}
	if w := post(strict, "/api/tests", `{"url":"https://203.0.113.7/","workers":1,"durationSeconds":1,"tls":{"insecure":true,"sni":"api.example.com","minVersion":"1.3"},"http":{"version":"2"},"connection":{"connectTimeoutMs":1,"maxConns":2}}`); w.Code != http.StatusCreated {
		t.Errorf("safe subset: %d %s", w.Code, w.Body.String())
	}
	strict.mu.Lock()
	for _, e := range strict.engines {
		e.Stop()
	}
	strict.mu.Unlock()
}

// The web CSV button downloads what the render writers produce, the same
// columns as brench run --csv.
func TestCSVEndpointUsesTheRenderWriters(t *testing.T) {
	s := newTestServer()
	fr := models.FinalResult{
		Test:      models.Test{ID: "csv-1", Status: models.StatusCompleted},
		Intervals: []models.IntervalStat{{T: 1, Requests: 10, RPS: 10, OK: 9, Failed: 1, P50Ms: 1.5, P95Ms: 2, P99Ms: 3, MaxMs: 4}},
		Steps:     []models.StepStats{{Name: "=login", Requests: 5}},
	}
	if err := s.store.Save(fr); err != nil {
		t.Fatal(err)
	}
	get := func(q string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tests/csv-1/csv"+q, nil))
		return w
	}
	var want bytes.Buffer
	_ = render.WindowsCSV(&want, fr)
	w := get("")
	if w.Code != 200 || w.Body.String() != want.String() || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") ||
		!strings.Contains(w.Header().Get("Content-Disposition"), "brench-csv-1-windows.csv") {
		t.Fatalf("windows: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	want.Reset()
	_ = render.StepsCSV(&want, fr)
	if w := get("?kind=steps"); w.Code != 200 || w.Body.String() != want.String() || !strings.Contains(w.Body.String(), "'=login") {
		t.Fatalf("steps: %d %q", w.Code, w.Body.String())
	}
	if w := get("?kind=nope"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad kind: %d", w.Code)
	}
	fr.Test.ID, fr.Steps = "csv-2", nil
	_ = s.store.Save(fr)
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tests/csv-2/csv?kind=steps", nil))
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "no steps") {
		t.Fatalf("no steps: %d %s", w.Code, w.Body.String())
	}
}
