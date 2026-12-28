package cli

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// --json, --share-dir and share uploads kept a URL's user:pass@ and
// ?api_key= values (curl -u with credentials in the URL kept both).
func TestRedactResultHidesURLCredentials(t *testing.T) {
	var fr models.FinalResult
	fr.Test.Config = models.TestConfig{URL: "https://u2:p2-secret@api.example.com/s?api_key=k-secret&page=1",
		Scenario: &models.Scenario{Steps: []models.Step{{URL: "https://api.example.com/x?token=t-secret"}}}}
	got := redactResult(fr).Test.Config
	all := got.URL + got.Scenario.Steps[0].URL
	for _, s := range []string{"p2-secret", "k-secret", "t-secret"} {
		if strings.Contains(all, s) {
			t.Errorf("%s kept in %s", s, all)
		}
	}
	if !strings.Contains(got.URL, "page=1") || fr.Test.Config.URL == got.URL {
		t.Errorf("url %s", got.URL)
	}
}

// Reports and the run log kept X-Hub-Signature and X-CSRF header values
// that brench serve's history hides: one rule for both.
func TestRedactResultHeadersMatchServe(t *testing.T) {
	var fr models.FinalResult
	fr.Test.Config = models.TestConfig{Headers: map[string]string{"X-Hub-Signature-256": "sha256=s1", "X-CSRF": "c1", "X-XSRF": "x1", "Accept": "a1"},
		Scenario: &models.Scenario{Steps: []models.Step{{Headers: map[string]string{"X-Signature": "s2"}}}}}
	got := redactResult(fr).Test.Config
	for _, h := range []string{"X-Hub-Signature-256", "X-CSRF", "X-XSRF"} {
		if got.Headers[h] != redacted {
			t.Errorf("%s = %q, want %q", h, got.Headers[h], redacted)
		}
	}
	if got.Scenario.Steps[0].Headers["X-Signature"] != redacted {
		t.Errorf("step X-Signature = %q", got.Scenario.Steps[0].Headers["X-Signature"])
	}
	if got.Headers["Accept"] != "a1" {
		t.Errorf("Accept = %q", got.Headers["Accept"])
	}
}
