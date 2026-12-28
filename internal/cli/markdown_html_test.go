package cli

import (
	"strings"
	"testing"
)

// Run, step and check names reached the Markdown summary as raw HTML
// (<svg onload=...> in a step name, <i> in a check name), which a renderer
// that allows inline HTML would draw or run.
func TestMarkdownEscapesNames(t *testing.T) {
	r := fixtureClosedScenario()
	r.Test.Config.Name = "<script>alert(1)</script>"
	r.Steps[0].Name = "<svg onload=alert(2)>"
	out := markdown(t, r)
	for _, raw := range []string{"<script>", "<svg onload"} {
		if strings.Contains(out, raw) {
			t.Errorf("raw HTML %q in the Markdown:\n%s", raw, out)
		}
	}
	assertContains(t, out, "### brench: &lt;script&gt;alert(1)&lt;/script&gt;", "| &lt;svg onload=alert(2)&gt; |")
}
