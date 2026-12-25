package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The web per-second panel shows a "workers scheduled" legend only for a
// run with worker stages (normalize's hasWorkers).
func TestWebPerSecondWorkersLegend(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "js", "report.js"))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(src), "export function perSecondMarkup(")
	end := strings.Index(string(src[start:]), "\n}\n")
	if start < 0 || end < 0 {
		t.Fatal("report.js: no perSecondMarkup")
	}
	norm, err := os.ReadFile(filepath.Join("..", "..", "web", "js", "normalize.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(norm), "hasWorkers: series.some((s) => s.workers > 0)") {
		t.Error("normalize.js does not derive hasWorkers from the windows")
	}
	script := `const html = (s, ...v) => s.reduce((o, x, i) => o + x + (i < v.length ? (Array.isArray(v[i]) ? v[i].join('') : v[i]) : ''), '');
const icon = () => '', HINT = { perSecond: '' }, say = (s) => s, HTTP_WORDS = { rate: 'req/s' };
` + strings.TrimPrefix(string(src[start:start+end+3]), "export ") + `
console.log([perSecondMarkup('rep', {}).includes('workers scheduled'), perSecondMarkup('rep', { workers: true }).includes('workers scheduled')].join(','));`
	path := filepath.Join(t.TempDir(), "ps.js")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "false,true" {
		t.Fatalf("got %s", got)
	}
}
