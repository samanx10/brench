package server

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestJSSyntax runs node --check on every web UI script (the UI has no
// build step, so a syntax error would only show in a browser). Skipped when
// node is not installed.
func TestJSSyntax(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	files, _ := filepath.Glob(filepath.Join("..", "..", "web", "js", "*.js"))
	if len(files) == 0 {
		t.Fatal("no scripts found")
	}
	for _, f := range files {
		if out, err := exec.Command(node, "--check", f).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", f, err, out)
		}
	}
}

// The web scatter colours WebSocket/gRPC samples by their ok bit and HTTP
// samples by status (sampleClass in charts.js, statusClass in util.js).
func TestWebScatterSampleClass(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := filepath.Join("..", "..", "web", "js")
	script := `const fs = require('fs'), path = require('path');
const util = fs.readFileSync(path.join(process.argv[1], 'util.js'), 'utf8');
const charts = fs.readFileSync(path.join(process.argv[1], 'charts.js'), 'utf8');
const sc = util.match(/export const statusClass = [\s\S]*?\n};\n/)[0].replace('export ', '');
const cls = charts.match(/export const sampleClass = .*\n/)[0].replace('export ', '');
const f = new Function(sc + cls + '; return sampleClass;')();
const got = [{ ok: true, status: -1 }, { ok: false, status: -1 }, { status: 200 }, { status: 404 }, { status: 503 }, { status: 0 }, { status: -1 }, { ok: true, status: 101 }].map(f);
process.stdout.write(got.join(','));`
	out, err := exec.Command(node, "-e", script, dir).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got, want := string(out), "ok,5xx,ok,4xx,5xx,net,ok,ok"; got != want {
		t.Fatalf("sampleClass: got %s, want %s", got, want)
	}
}
