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
