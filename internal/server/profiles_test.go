package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/models"
)

// Saved setups used a package-level map loaded from ./data/profiles.json at
// init (any brench command read it) and written there whatever --store-path
// said, with no limit on how many. They now follow the store path, stay in
// memory without one, and are capped.
func TestProfilesFollowStorePathAndAreCapped(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Limits = models.DefaultLimits()
	cfg.StorePath = filepath.Join(dir, "runs.json")
	h := NewWithConfig(cfg, nil).Handler()
	post := func(h http.Handler, name string) int {
		req := httptest.NewRequest("POST", "/api/profiles", strings.NewReader(fmt.Sprintf(`{"name":%q,"config":{"url":"https://example.com/"}}`, name)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := post(h, "one"); c != http.StatusCreated {
		t.Fatalf("POST: %d", c)
	}
	if _, err := os.Stat(filepath.Join(dir, "profiles.json")); err != nil {
		t.Fatalf("profiles not saved next to the store: %v", err)
	}
	// A second server on the same store path sees the profile; one without a
	// store path does not, and writes nothing.
	h2 := NewWithConfig(cfg, nil).Handler()
	rec := httptest.NewRecorder()
	h2.ServeHTTP(rec, httptest.NewRequest("GET", "/api/profiles/one", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("reload: %d", rec.Code)
	}
	mem := cfg
	mem.StorePath = ""
	h3 := NewWithConfig(mem, nil).Handler()
	rec = httptest.NewRecorder()
	h3.ServeHTTP(rec, httptest.NewRequest("GET", "/api/profiles/one", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("memory-only server sees another server's profile: %d", rec.Code)
	}
	for i := range maxProfiles {
		if c := post(h3, fmt.Sprint("p", i)); c != http.StatusCreated {
			t.Fatalf("profile %d: %d", i, c)
		}
	}
	if c := post(h3, "one-too-many"); c != http.StatusConflict {
		t.Fatalf("over the cap: %d, want 409", c)
	}
	if c := post(h3, "p0"); c != http.StatusCreated {
		t.Fatalf("replacing an existing profile at the cap: %d", c)
	}
}
