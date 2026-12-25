package compare

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// Query secrets and URL userinfo in the two targets must not survive Redact:
// serve's compare API, MCP and vs --json all publish its output.
func TestRedactScrubsTargetURLs(t *testing.T) {
	a := "http://alice:pw-a@a.example/x?api_key=SECRET-A&page=2"
	b := "https://b.example/y?token=SECRET-B"
	c := models.Comparison{
		Config: models.VsConfig{Base: models.TestConfig{URL: a}, TargetA: a, TargetB: b},
		A:      models.VsSide{Target: a, Result: models.FinalResult{Test: models.Test{Config: models.TestConfig{URL: a}}}},
		B:      models.VsSide{Target: b, Result: models.FinalResult{Test: models.Test{Config: models.TestConfig{URL: b}}}},
	}
	out, err := json.Marshal(Redact(c))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"SECRET-A", "SECRET-B", "pw-a", "alice"} {
		if strings.Contains(string(out), secret) {
			t.Errorf("redacted comparison still holds %q: %s", secret, out)
		}
	}
	if !strings.Contains(string(out), "page=2") {
		t.Errorf("non-secret query dropped: %s", out)
	}
}
