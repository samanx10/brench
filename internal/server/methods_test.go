package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/samanx10/brench/internal/models"
)

// A wrong method on a known route is 405 with Allow, not 404 or 200.
func TestWrongMethodIs405WithAllow(t *testing.T) {
	s := newTestServer()
	s.SetWebFS(fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})
	if err := s.store.Save(models.FinalResult{SchemaVersion: models.SchemaVersion, Test: models.Test{ID: "saved1", Status: models.StatusCompleted}}); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPost, "/api/tests/saved1", "GET, DELETE"},
		{http.MethodGet, "/api/tests/saved1/stop", "POST"},
		{http.MethodDelete, "/api/tests/saved1/results", "GET"},
		{http.MethodPut, "/api/tests/saved1/csv", "GET"},
		{http.MethodPost, "/metrics", "GET, HEAD"},
		{http.MethodDelete, "/readyz", "GET, HEAD"},
		{http.MethodPost, "/health", "GET, HEAD"},
		{http.MethodPost, "/s/x", "GET, HEAD"},
		{http.MethodPut, "/api/tests", "GET, POST"},
		{http.MethodPut, "/api/trash", "GET, HEAD"},
		{http.MethodGet, "/api/trash/restore", "POST"},
		{http.MethodPost, "/api/capabilities", "GET, HEAD"},
		{http.MethodDelete, "/api/insights", "POST"},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s: %d Allow %q, want 405 Allow %q (%s)", tc.method, tc.path, w.Code, w.Header().Get("Allow"), tc.allow, w.Body.String())
		}
	}
	for _, tc := range []struct {
		method, path string
		code         int
	}{
		{http.MethodGet, "/api/tests/saved1/nope", http.StatusNotFound},
		{http.MethodGet, "/api/tests/saved1", http.StatusOK},
		{http.MethodGet, "/readyz", http.StatusOK},
		{http.MethodHead, "/metrics", http.StatusOK},
		{http.MethodGet, "/s/x", http.StatusOK},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.code {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, w.Code, tc.code)
		}
	}
}
