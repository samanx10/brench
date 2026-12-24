package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestShareEndpoints(t *testing.T) {
	s := newTestServer()
	data, err := os.ReadFile("../render/testdata/run-closed.json")
	if err != nil {
		t.Fatal(err)
	}
	var fr models.FinalResult
	if err := json.Unmarshal(data, &fr); err != nil {
		t.Fatal(err)
	}
	fr.Test.ID = "share-1"
	if err := s.store.Save(fr); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	for _, asset := range []string{"poster.svg", "og.svg", "badge.svg"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tests/share-1/"+asset+"?theme=light&download=1", nil))
		if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "<svg") {
			t.Fatalf("%s: %d %.80s", asset, w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
			t.Errorf("%s: content type %q", asset, ct)
		}
		if !strings.Contains(w.Header().Get("Content-Disposition"), "brench-share-1-"+asset) {
			t.Errorf("%s: disposition %q", asset, w.Header().Get("Content-Disposition"))
		}
	}
	// results and report.html still served by the old subroute handler
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tests/share-1/results", nil))
	if w.Code != 200 {
		t.Errorf("results route broken: %d", w.Code)
	}
	for path, want := range map[string]int{
		"/api/tests/nope/og.svg":            404,
		"/api/tests/share-1/og.svg?theme=x": 400,
		"/api/compare/nope/poster.svg":      404,
		"/api/llm/nope/badge.svg":           404,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}
