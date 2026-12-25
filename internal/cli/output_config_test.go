package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// brench run -f brench.json -o brench.json truncated the config and wrote
// the result over it; the next run could not read it. Refused up front.
func TestOutputMayNotOverwriteTheConfigFile(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "brench.json")
	orig := `{"url":"https://example.com/","durationSeconds":1}`
	if err := os.WriteFile(cfg, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-o", cfg}, {"--json", cfg}, {"--json", filepath.Join(dir, ".", "brench.json")}} {
		var out, errb bytes.Buffer
		a := &App{stdout: &out, stderr: &errb, getenv: func(string) string { return "" }}
		code := a.Main(append([]string{"run", "-f", cfg}, args...))
		if code != ExitUsage || !strings.Contains(errb.String(), "would overwrite the config file") {
			t.Fatalf("%v: exit %d, stderr %s", args, code, errb.String())
		}
		if b, _ := os.ReadFile(cfg); string(b) != orig {
			t.Fatalf("%v: config changed: %s", args, b)
		}
	}
}
