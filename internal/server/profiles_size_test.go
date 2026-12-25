package server

import (
	"encoding/json"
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

// Saved setups are capped in total size as well as in number, so the file
// rewritten on every save stays small (8 MiB at most): before, 200 setups
// of 1 MiB meant a 200 MiB rewrite per request. Replacing a setup counts
// its new size only, deleting frees space, and a file over the limits
// (written by hand or by an older build) loads only what fits.
func TestProfilesAreCappedInTotalSize(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Limits = models.DefaultLimits()
	cfg.StorePath = filepath.Join(dir, "runs.json")
	h := NewWithConfig(cfg, nil).Handler()
	big := strings.Repeat("x", 1000<<10) // ~1000 KiB per setup
	post := func(name string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/profiles", strings.NewReader(fmt.Sprintf(`{"name":%q,"config":{"url":"https://example.com/","body":%q}}`, name, big))))
		return rec.Code, rec.Body.String()
	}
	for i := range 8 {
		if c, b := post(fmt.Sprintf("p%d", i)); c != http.StatusCreated {
			t.Fatalf("setup %d: %d %s", i, c, b)
		}
	}
	if c, b := post("p8"); c != http.StatusConflict || !strings.Contains(b, "8 MiB") {
		t.Fatalf("9th big setup: %d %s", c, b)
	}
	// A request body over 1 MiB is refused as too large, not as bad JSON.
	rec0 := httptest.NewRecorder()
	h.ServeHTTP(rec0, httptest.NewRequest("POST", "/api/profiles", strings.NewReader(fmt.Sprintf(`{"name":"huge","config":{"url":"https://example.com/","body":%q}}`, strings.Repeat("x", 1200<<10)))))
	if rec0.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec0.Body.String(), "at most 1024 KiB") {
		t.Fatalf("1.2 MiB setup: %d %s", rec0.Code, rec0.Body.String())
	}
	if c, b := post("p8"); c != http.StatusConflict || !strings.Contains(b, "8 MiB") {
		t.Fatalf("9th big setup: %d %s", c, b)
	}
	if c, _ := post("p3"); c != http.StatusCreated {
		t.Fatalf("replacing a setup of the same size: %d", c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("DELETE", "/api/profiles/p0", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d", rec.Code)
	}
	if c, b := post("p8"); c != http.StatusCreated {
		t.Fatalf("after a delete: %d %s", c, b)
	}
	if fi, err := os.Stat(filepath.Join(dir, "profiles.json")); err != nil || fi.Size() > maxProfilesBytes+64<<10 {
		t.Fatalf("profiles.json: %v, %d bytes", err, fi.Size())
	}

	// A file over the limit loads what fits.
	var list []Profile
	for i := range 12 {
		list = append(list, Profile{Name: fmt.Sprintf("q%02d", i), Config: models.TestConfig{URL: "https://example.com/", Body: big}})
	}
	b, _ := json.Marshal(list)
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "profiles.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	ps := newProfileStore(filepath.Join(dir2, "runs.json"))
	if len(ps.m) != 8 || ps.total > maxProfilesBytes {
		t.Fatalf("loaded %d setups, %d bytes", len(ps.m), ps.total)
	}
}
