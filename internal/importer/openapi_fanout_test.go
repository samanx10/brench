package importer

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Six levels of schemas with 14 properties each referencing the next
// level: a 5 KB spec. Generation had no budget, so the import built 14^5
// (half a million) values; the audit measured 76 s for a 3 KB spec.
func TestOpenAPIFanOutSchemaImportsQuickly(t *testing.T) {
	const levels, width = 6, 14
	var b strings.Builder
	b.WriteString("openapi: 3.0.0\ninfo: {title: t, version: \"1\"}\nservers: [{url: \"https://api.example.com\"}]\n")
	b.WriteString("paths:\n  /x:\n    post:\n      requestBody:\n        content:\n          application/json:\n            schema: {$ref: \"#/components/schemas/L0\"}\n      responses: {\"200\": {description: ok}}\n")
	b.WriteString("components:\n  schemas:\n")
	for l := range levels {
		fmt.Fprintf(&b, "    L%d:\n      type: object\n      required: [p0]\n      properties:\n", l)
		for p := range width {
			if l == levels-1 {
				fmt.Fprintf(&b, "        p%d: {type: integer}\n", p)
			} else {
				fmt.Fprintf(&b, "        p%d: {$ref: \"#/components/schemas/L%d\"}\n", p, l+1)
			}
		}
	}
	start := time.Now()
	var notes []string
	cfg, _, _, err := ImportOpenAPI([]byte(b.String()), OpenAPIOptions{Methods: []string{"POST"}, OnNote: func(n string) { notes = append(notes, n) }})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("import took %v", d)
	}
	if len(cfg.Scenario.Steps) != 1 || len(cfg.Scenario.Steps[0].Body) > 1<<20 || !strings.Contains(cfg.Scenario.Steps[0].Body, `"p0"`) {
		t.Fatalf("steps %d body %d bytes, notes %v", len(cfg.Scenario.Steps), len(cfg.Scenario.Steps[0].Body), notes)
	}
	if !strings.Contains(strings.Join(notes, "\n"), "left out") {
		t.Errorf("no note about the cut: %v", notes)
	}
}
