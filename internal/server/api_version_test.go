package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVersionCheckRoute(t *testing.T) {
	s := newTestServer()
	get := func() (int, map[string]any) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/version/check", nil)
		req.Host = "127.0.0.1:8080"
		s.Handler().ServeHTTP(rec, req)
		var m map[string]any
		_ = json.NewDecoder(rec.Body).Decode(&m)
		return rec.Code, m
	}
	if code, _ := get(); code != http.StatusNotFound {
		t.Fatalf("without a check: %d, want 404", code)
	}
	calls := 0
	fail := true
	s.SetVersionCheck(func(context.Context) (VersionCheck, error) {
		calls++
		if fail {
			return VersionCheck{}, errors.New("could not reach GitHub")
		}
		return VersionCheck{Version: "v0.2.0", Latest: "v0.3.0", UpdateAvailable: true, Note: "A newer release is available: v0.3.0 (you have v0.2.0)."}, nil
	})
	if code, m := get(); code != http.StatusBadGateway || m["error"] != "could not reach GitHub" {
		t.Fatalf("failed check: %d %v", code, m)
	}
	fail = false
	for i := 0; i < 3; i++ {
		if code, m := get(); code != http.StatusOK || m["updateAvailable"] != true || m["latest"] != "v0.3.0" {
			t.Fatalf("check: %d %v", code, m)
		}
	}
	if calls != 2 {
		t.Fatalf("GitHub asked %d times; a good answer should be kept (want 2: the failure, then one)", calls)
	}
}
