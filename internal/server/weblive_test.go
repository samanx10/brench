package server

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// runWebFuncs extracts top-level `export function` declarations by name from a
// web/js file and runs script against them in node. Skips without node.
func runWebFuncs(t *testing.T, file string, names []string, script string) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "js", file))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, n := range names {
		start := strings.Index(string(src), "export function "+n+"(")
		if start < 0 {
			// a one-line `export const name = ...;`
			start = strings.Index(string(src), "export const "+n+" = ")
			if start < 0 {
				t.Fatalf("%s: no export function or const %s", file, n)
			}
			end := strings.Index(string(src[start:]), "\n")
			b.WriteString(strings.TrimPrefix(string(src[start:start+end+1]), "export "))
			continue
		}
		end := strings.Index(string(src[start:]), "\n}\n")
		if end < 0 {
			t.Fatalf("%s: %s has no end", file, n)
		}
		b.WriteString(strings.TrimPrefix(string(src[start:start+end+3]), "export "))
	}
	b.WriteString(script)
	path := filepath.Join(t.TempDir(), "check.js")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// The live view's fixed-rate tile counts completions as they happen (like the
// terminal dashboard), so a stall reads below target and the catch-up after it
// reads above target with "catching up", never as more than was asked for.
func TestWebLiveCompletedRate(t *testing.T) {
	got := runWebFuncs(t, "live.js", []string{"completedRate", "rateNote"}, `
const pts = []; const out = [];
// 1,000/s target: steady, then a stall (nothing completes), then the backlog clears.
const totals = [[0, 0], [500, 500], [1000, 1000], [1500, 1500], [2000, 1500], [2500, 1500], [3000, 1500], [3500, 2900], [4000, 3800], [4500, 4300], [5000, 4800]];
for (const [t, n] of totals) { const r = completedRate(pts, t, n); out.push(r === null ? 'null' : Math.round(r) + (rateNote(r, 1000) ? ':' + rateNote(r, 1000) : '')); }
console.log(out.join(' '));
console.log([rateNote(1000, 1000), rateNote(1040, 1000), rateNote(0, 1000), rateNote(500, 0)].map((x) => x || '-').join(' '));
`)
	lines := strings.Split(got, "\n")
	if len(lines) != 2 {
		t.Fatalf("output: %q", got)
	}
	if want := "null 1000 1000 1000 500:below target 0 0 1400:catching up 2300:catching up 1400:catching up 1000"; strings.TrimSpace(lines[0]) != want {
		t.Errorf("rates:\n got %s\nwant %s", lines[0], want)
	}
	if want := "- - - -"; strings.TrimSpace(lines[1]) != want {
		t.Errorf("notes: got %s, want %s", lines[1], want)
	}
}

// The run and compare forms check the stream fields against the method kind
// Discover found, the way the engine does, and put them on the CLI line.
func TestWebGRPCStreamFields(t *testing.T) {
	got := runWebFuncs(t, "proto.js", []string{"grpcKind", "protoError"}, `
const knownKinds = { r: { 'a.S/Echo': 'unary', 'a.S/Stream': 'server-streaming', 'a.S/Collect': 'client-streaming', 'a.S/Chat': 'bidi-streaming' } };
const cfg = (method, g, rps) => ({ protocol: 'grpc', requestsPerSecond: rps, grpc: { method, ...g } });
const cases = [
  cfg('a.S/Echo', { streamMessages: 5 }, 100),
  cfg('a.S/Stream', { streamRate: 5 }, 100),
  cfg('a.S/Stream', { streamMessages: 5 }, 100),
  cfg('a.S/Collect', { streamMessages: 5, streamRate: 50 }, 100),
  cfg('a.S/Chat', { streamRate: 20 }, 100),
  cfg('a.S/Chat', { streamRate: 20 }, 0),
  cfg('a.S/Chat', { streamMessages: 1.5 }, 0),
  cfg('x.Y/Typed', { streamRate: 20 }, 100),
];
console.log(cases.map((c) => { const e = protoError('r', c); return e ? e[1] : 'ok'; }).join(' '));
`)
	if want := "rGrpcStreamMsgs rGrpcStreamRate ok ok rGrpcStreamRate ok rGrpcStreamMsgs ok"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "js", "proto.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"p.push('--stream-messages', g.streamMessages)", "p.push('--stream-rate', g.streamRate)"} {
		if !strings.Contains(string(src), s) {
			t.Errorf("protoCli is missing %s", s)
		}
	}
}

// fmtMs in util.js and rptFmtMs (the HTML report) are one rule; tiny deltas
// print the engine's 1 µs unit without padding zeros (0.003, not 0.00300).
func TestWebFmtMsMatchesReport(t *testing.T) {
	vals := []float64{0.003, -0.003, 0.0035, 0.04, 0.0012, 0.01, 0.412, 0.0371, 0.5, 0.0004, 1.234, 14.857, 486.4, 0.7114}
	var js strings.Builder
	js.WriteString("const nf0 = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 });\nconst isNum = (v) => typeof v === 'number' && Number.isFinite(v);\nconsole.log([")
	var want []string
	for i, v := range vals {
		if i > 0 {
			js.WriteString(",")
		}
		js.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
		want = append(want, rptFmtMs(v))
	}
	js.WriteString("].map(fmtMs).join('|'));\n")
	got := runWebFuncs(t, "util.js", []string{"fmtMs"}, js.String())
	if w := strings.Join(want, "|"); got != w {
		t.Fatalf("web fmtMs %s\nreport     %s", got, w)
	}
	if !strings.HasPrefix(got, "0.003|-0.003|0.0035|0.040|") {
		t.Fatalf("tiny values: %s", got)
	}
}

// The gRPC CLI line puts a pretty-printed Discover template on one line and
// quotes it for a POSIX shell: a shell reads back the compact JSON exactly,
// quotes and big int64 digits included.
func TestWebGRPCCliCompactsData(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "js", "proto.js"))
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(src), "const shq = ")
	if i < 0 {
		t.Fatal("proto.js has no shq")
	}
	shq := string(src[i : i+strings.Index(string(src[i:]), "\n")+1])
	got := runWebFuncs(t, "proto.js", []string{"compactJSON", "protoCli"}, shq+`
const data = '{\n  "name": "it\'s a \\"test\\"  with  spaces",\n  "id": 9007199254740993,\n  "tags": [ "a", "b" ]\n}';
const p = protoCli({ protocol: 'grpc', url: '127.0.0.1:50051', grpc: { method: 'a.S/Echo', data, plaintext: true } });
console.log(JSON.stringify({ line: p.join(' '), arg: p[p.indexOf('--data') + 1], plain: compactJSON('not json\n x'), compact: compactJSON(data) }));
`)
	var out struct{ Line, Arg, Plain, Compact string }
	if err := json.Unmarshal([]byte(got), &out); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	want := `{"name":"it's a \"test\"  with  spaces","id":9007199254740993,"tags":["a","b"]}`
	if out.Compact != want {
		t.Fatalf("compact %s\nwant    %s", out.Compact, want)
	}
	if strings.Contains(out.Line, "\n") || out.Plain != "not json\n x" {
		t.Fatalf("line %q plain %q", out.Line, out.Plain)
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh to read the quoting back")
	}
	back, err := exec.Command(sh, "-c", "printf '%s' "+out.Arg).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(back) != want {
		t.Fatalf("shell read %s\nwant       %s", back, want)
	}
}

// The web report's step table adds a Skipped column only when a run has
// skipped weighted picks; old reports (no field) render as before.
func TestWebStepsSkippedColumn(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "js", "report.js"))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(src), "function stepsMarkup(")
	end := strings.Index(string(src[start:]), "\n}\n")
	if start < 0 || end < 0 {
		t.Fatal("report.js: no stepsMarkup")
	}
	script := `const html = (s, ...v) => s.reduce((o, x, i) => o + x + (i < v.length ? (Array.isArray(v[i]) ? v[i].join('') : v[i]) : ''), '');
const fmtInt = (n) => String(n), lat = (v) => String(v), statusLabel = (c) => c;
` + string(src[start:start+end+3]) + `
const st = (name, skipped) => ({ name, requests: 10, failed: 0, latency: { p50: 1, p95: 2, p99: 3, max: 4 }, statusCodes: { 200: 10 }, ...(skipped === undefined ? {} : { skipped }) });
const cfg = { scenario: { mode: 'weighted' } };
const a = stepsMarkup({ cfg, steps: [st('login'), st('item')] });
const b = stepsMarkup({ cfg, steps: [st('login'), st('item', 7)] });
console.log([a.includes('Skipped'), b.includes('<th scope="col" class="r">Skipped</th>'), b.includes('data-label="Skipped">7<'), b.includes('data-label="Skipped">0<'), b.includes('not failures')].join(','));`
	path := filepath.Join(t.TempDir(), "steps.js")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "false,true,true,true,true" {
		t.Fatalf("got %s", got)
	}
}
