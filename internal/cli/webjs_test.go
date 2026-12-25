package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/web"
)

// The run form's default Content-Type row must not be sent on requests with
// no body (GETs). collectConfig filters headers through bodyHeaders; when
// node is installed the function is also run on both cases.
func TestWebContentTypeOnlyWithBody(t *testing.T) {
	src, err := web.FS.ReadFile("js/config.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "headers: bodyHeaders(readKV($('headers')), ") {
		t.Fatal("collectConfig must filter headers through bodyHeaders")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; static check only")
	}
	path := filepath.Join(t.TempDir(), "config.js")
	if err := os.WriteFile(path, src, 0o600); err != nil {
		t.Fatal(err)
	}
	script := `const src = require('fs').readFileSync(process.argv[1], 'utf8');
const m = src.match(/export function bodyHeaders[\s\S]*?\n}\n/)[0].replace('export ', '');
const f = new Function(m + '; return bodyHeaders;')();
const h = { 'Content-Type': 'application/json', 'X-Api': '1' };
process.stdout.write(JSON.stringify(f(h, '')) + '|' + JSON.stringify(f(h, '{}')));`
	out, err := exec.Command(node, "-e", script, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got, want := string(out), `{"X-Api":"1"}|{"Content-Type":"application/json","X-Api":"1"}`; got != want {
		t.Fatalf("bodyHeaders: got %s, want %s", got, want)
	}
}
