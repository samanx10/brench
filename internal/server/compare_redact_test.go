package server

import (
	"io"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/models"
)

// Comparisons stored before Redact covered the targets kept ?api_key= and
// user:pass@ in targetA/targetB and a.target; GET /api/compare and
// /api/compare/{id} served them as stored.
func TestStoredComparisonsAreRedactedOnRead(t *testing.T) {
	cfg := config.Default()
	cfg.Limits = models.DefaultLimits()
	cfg.StorePath = filepath.Join(t.TempDir(), "runs.json")
	s := NewWithConfig(cfg, nil)
	a := "http://alice:pw-a@a.example/?api_key=SECRET-A"
	old := models.Comparison{ID: "cmp-old", Status: models.StatusCompleted, CreatedAt: time.Now(),
		Config: models.VsConfig{TargetA: a, TargetB: "https://b.example/", Base: models.TestConfig{Headers: map[string]string{"Authorization": "Bearer SECRET-H"}}},
		A:      models.VsSide{Target: a}}
	if err := s.compares().store.Save(old); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/compare", "/api/compare/cmp-old"} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		body, _ := io.ReadAll(rec.Body)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", path, rec.Code, body)
		}
		for _, secret := range []string{"SECRET-A", "pw-a", "SECRET-H"} {
			if strings.Contains(string(body), secret) {
				t.Errorf("%s still serves %q", path, secret)
			}
		}
	}
}
