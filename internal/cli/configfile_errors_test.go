package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConfigFileErrorsSayWhatToDo: each config mistake names the line and
// the fix, and never a Go type name.
func TestConfigFileErrorsSayWhatToDo(t *testing.T) {
	dir := t.TempDir()
	cases := []struct{ name, body, want string }{
		{"a.yaml", "url: https://example.com\nduration: 5\n", `line 2: unknown field "duration" (did you mean "durationSeconds"?)`},
		{"b.yaml", "url: https://example.com\nworkerz: 5\n", `did you mean "workers"?`},
		{"c.yaml", "url: https://example.com\nworkers: ten\n", `line 2: "ten" should be a whole number`},
		{"d.yaml", "url: https://example.com\nscenario:\n  steps:\n    - url: https://example.com\n      thinkTime: 5\n", `did you mean "thinkTimeMs"?`},
		{"e.yaml", "url: [\n", "not valid YAML"},
		{"f.json", "{\"url\": \"https://example.com\",\n \"rps\": 5}", `did you mean "requestsPerSecond"?`},
		{"g.json", "{\"url\": \"https://example.com\",\n \"workers\": \"ten\"}", "line 2: workers should be a whole number, not a JSON string"},
		{"h.json", "{\"url\": \"https://example.com\",\n,}", "line 2: not valid JSON"},
		{"i.json", "{\"url\": ", "ends early"},
		{"j.yaml", "zzzzzzzzzz: 1\n", "see docs/guide for the config fields"},
		{"k.json", `{"url":"http://x"}{"url":"y","bogus":1}`, "more than one document"},
		{"l.yaml", "url: https://example.com\n---\nbogus: 1\n", "more than one document"},
	}
	for _, c := range cases {
		p := filepath.Join(dir, c.name)
		if err := os.WriteFile(p, []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadConfigFile(p)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
			continue
		}
		if strings.Contains(err.Error(), "models.") || strings.Contains(err.Error(), "Go struct") {
			t.Errorf("%s: error leaks Go types: %v", c.name, err)
		}
	}
	_, err := LoadConfigFile(filepath.Join(dir, "missing.yaml"))
	if err == nil || !strings.Contains(err.Error(), "not found: check the path") {
		t.Errorf("missing file: %v", err)
	}
}

func TestSuggestField(t *testing.T) {
	for in, want := range map[string]string{
		"duration": "durationSeconds", "Workers": "workers", "concurrency": "workers",
		"maxP99": "maxP99Ms", "headres": "headers", "qqqqqqqq": "",
	} {
		if got := suggestField(in); got != want {
			t.Errorf("suggestField(%q) = %q, want %q", in, got, want)
		}
	}
}
