package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/models"
)

// vs --json, --md and --share write redactComparison's output: the targets
// must lose URL userinfo and query secrets, and a body redacted twice (MCP
// runs compare.Redact first) must keep its real size.
func TestRedactComparisonTargetsAndBodySize(t *testing.T) {
	a := "http://alice:pw-a@a.example/x?api_key=SECRET-A"
	b := "https://b.example/y?token=SECRET-B"
	base := models.TestConfig{URL: a, Body: "0123456789"}
	c := models.Comparison{
		Config: models.VsConfig{Base: base, TargetA: a, TargetB: b},
		A:      models.VsSide{Target: a, Result: models.FinalResult{Test: models.Test{Config: base}}},
		B:      models.VsSide{Target: b, Result: models.FinalResult{Test: models.Test{Config: base}}},
	}
	for name, got := range map[string]models.Comparison{
		"cli": redactComparison(c),
		"mcp": redactComparison(compare.Redact(c)),
	} {
		out, _ := json.Marshal(got)
		for _, secret := range []string{"SECRET-A", "SECRET-B", "pw-a", "alice"} {
			if strings.Contains(string(out), secret) {
				t.Errorf("%s: still holds %q", name, secret)
			}
		}
		if got.Config.Base.Body != "[redacted: 10 bytes]" || got.A.Result.Test.Config.Body != "[redacted: 10 bytes]" {
			t.Errorf("%s: body %q / %q, want [redacted: 10 bytes]", name, got.Config.Base.Body, got.A.Result.Test.Config.Body)
		}
	}
}
