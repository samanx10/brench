package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Result uploads (up to 16 MiB each) are decoded at most maxBigPosts at a
// time; one more is answered 503 with Retry-After instead of queueing.
func TestBigResultUploadsAreBounded(t *testing.T) {
	s := newTestServer()
	for range maxBigPosts {
		s.bigPosts <- struct{}{}
	}
	for _, path := range []string{"/api/insights", "/api/csv", "/api/report.html"} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`)))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s while full: %d %s", path, rec.Code, rec.Body)
		}
	}
	<-s.bigPosts
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/insights", strings.NewReader(`{}`)))
	if rec.Code == http.StatusServiceUnavailable {
		t.Errorf("with a free slot: %d", rec.Code)
	}
	if len(s.bigPosts) != maxBigPosts-1 {
		t.Errorf("slot not released: %d in use", len(s.bigPosts))
	}
}
