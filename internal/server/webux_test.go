package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The sample (?) in the first-run guide must not swallow clicks on the
// preset cards (S16 W1): its hit-area ::after is absolutely positioned, so
// the span itself has to stay positioned and the ::after is switched off.
// The browser check (elementFromPoint on every .preset) is in
// .agents/handoff/s16-webux.md; this keeps the CSS from regressing.
func TestWebHelpDemoDoesNotCoverPresets(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "web", "views.css"))
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	rule := regexp.MustCompile(`(?m)^\.help-demo \{([^}]*)\}`).FindStringSubmatch(css)
	if rule == nil {
		t.Fatal("no .help-demo rule")
	}
	if strings.Contains(rule[1], "position: static") || !strings.Contains(rule[1], "position: relative") || !strings.Contains(rule[1], "pointer-events: none") {
		t.Errorf(".help-demo must stay positioned and ignore the pointer: %s", rule[1])
	}
	if !regexp.MustCompile(`\.help-demo::after \{ content: none; \}`).MatchString(css) {
		t.Error(".help-demo::after must be switched off (content: none)")
	}
	// Any other hit-area expander (an absolutely positioned ::after with a
	// negative inset) needs a positioned host too.
	for _, m := range regexp.MustCompile(`(?m)^([^{}\n]+)::after \{[^}]*position: absolute;[^}]*inset: -`).FindAllStringSubmatch(css, -1) {
		host := strings.TrimSpace(m[1])
		if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(host) + ` \{[^}]*position: (absolute|relative|fixed|sticky)`).MatchString(css) {
			t.Errorf("%s::after expands the hit area but %s is not positioned", host, host)
		}
	}
}

func TestWebRelTime(t *testing.T) {
	got := runWebModule(t, `
const { relTime } = await import('./js/util.js');
const now = Date.parse('2026-12-27T12:00:00Z');
const at = (s) => relTime(new Date(now - s * 1000).toISOString(), now);
process.stdout.write(JSON.stringify([at(10), at(300), at(3 * 3600), at(30 * 3600), at(4 * 86400), at(9 * 86400), at(-3600), relTime('nope', now)]));`)
	var out []string
	if err := json.Unmarshal([]byte(got), &out); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	want := []string{"just now", "5 min ago", "3 h ago", "yesterday", "4 days ago", "", "", ""}
	for i := range want {
		if out[i] != want[i] {
			t.Errorf("case %d: %q, want %q", i, out[i], want[i])
		}
	}
}

// The address bar gets the setup without its secrets.
func TestWebLinkableConfig(t *testing.T) {
	got := runWebModule(t, `
const { linkableConfig } = await import('./js/config.js');
const cfg = { url: 'https://ada:pw@api.example.com/x?page=2&api_key=abc', headers: { Authorization: 'Bearer s', 'X-Api-Key': 'k', 'X-Session-Token': 't', Accept: 'json', 'Content-Type': 'application/json' },
  data: { rows: [{ u: 'ada' }] }, tls: { caPem: '-----BEGIN', sni: 'x' }, connection: { proxy: 'http://bob:pw@proxy:3128' },
  scenario: { steps: [{ url: 'https://api.example.com/?token=zz', headers: { Cookie: 'c=1', Accept: 'a' } }] } };
const out = linkableConfig(cfg);
process.stdout.write(JSON.stringify({ out, orig: cfg.headers.Authorization }));`)
	var r struct {
		Out  map[string]any `json:"out"`
		Orig string         `json:"orig"`
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	s, _ := json.Marshal(r.Out)
	for _, secret := range []string{"Bearer s", `"k"`, `"t"`, "ada:pw", "abc", "bob:pw", "BEGIN", "c=1", "zz", `"u":"ada"`} {
		if strings.Contains(string(s), secret) {
			t.Errorf("linkable config still holds %s: %s", secret, s)
		}
	}
	for _, kept := range []string{"page=2", `"Accept":"json"`, "application/json", `"sni":"x"`, "proxy:3128"} {
		if !strings.Contains(string(s), kept) {
			t.Errorf("linkable config lost %s: %s", kept, s)
		}
	}
	if r.Orig != "Bearer s" {
		t.Error("linkableConfig changed its input")
	}
}

func TestWebStepRate(t *testing.T) {
	got := runWebModule(t, `
const { stepRate } = await import('./js/live.js');
process.stdout.write(JSON.stringify([stepRate(100, 1), stepRate(100, -1), stepRate(5, 1), stepRate(5, -1), stepRate(1, -1), stepRate(0, 1)]));`)
	if got != "[110,90,6,4,1,2]" {
		t.Fatalf("stepRate: %s", got)
	}
}

// The feedback link fills in the version, the view and the browser family,
// and nothing about the run.
func TestWebFeedbackURL(t *testing.T) {
	got := runWebModule(t, `
const { feedbackUrl, browserLine } = await import('./js/support.js');
const ua = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36';
process.stdout.write(JSON.stringify([feedbackUrl('v0.3.0', 'compare', ua), browserLine(ua), browserLine('Mozilla/5.0 (Macintosh; Intel Mac OS X 14_1) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Safari/605.1.15')]));`)
	var out []string
	if err := json.Unmarshal([]byte(got), &out); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	if !strings.HasPrefix(out[0], "https://github.com/samanx10/brench/issues/new?") {
		t.Errorf("url %s", out[0])
	}
	for _, want := range []string{"v0.3.0", "compare+view", "Chrome+131+on+Windows"} {
		if !strings.Contains(out[0], want) {
			t.Errorf("feedback url lacks %q: %s", want, out[0])
		}
	}
	if out[1] != "Chrome 131 on Windows" || out[2] != "Safari 17 on macOS" {
		t.Errorf("browserLine: %q %q", out[1], out[2])
	}
}

// The web report's nines chart and heatmap (web/js/nines.js) read the same
// histogram and samples the same way as the HTML report (report_nines.go).
func TestWebNinesMatchesGo(t *testing.T) {
	fx := loadFixture(t)
	got := runWebModule(t, `
const { ninesSteps, heatBins } = await import('./js/nines.js');
const d = fixture('report-v2');
const m = ninesSteps(d.histogram);
const h = heatBins(d.samples, d.durationSec);
process.stdout.write(JSON.stringify({ xMax: m.xMax, lo: m.lo, hi: m.hi, log: m.log, steps: m.steps.map((s) => [s.x1, s.y]),
  heat: { cols: h.cols, rows: h.rows, colSec: h.colSec, e0: h.e0, e1: h.e1, max: h.max, plotted: h.plotted, sum: [...h.cells].reduce((a, x) => a + x, 0) } }));`)
	var js struct {
		XMax, Lo, Hi float64
		Log          bool
		Steps        [][2]float64
		Heat         struct {
			Cols, Rows, Max, Plotted, Sum int
			ColSec, E0, E1                float64
		}
	}
	if err := json.Unmarshal([]byte(got), &js); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	pts, xMax, lo, hi := rptNinesSteps(fx.Histogram)
	if js.XMax != xMax || js.Lo != lo || js.Hi != hi || js.Log != rptNinesLogY(lo, hi) {
		t.Fatalf("domain: js %v %v %v %v, go %v %v %v", js.XMax, js.Lo, js.Hi, js.Log, xMax, lo, hi)
	}
	if len(js.Steps) == 0 || len(js.Steps) > len(pts) {
		t.Fatalf("js has %d steps, go %d points", len(js.Steps), len(pts))
	}
	for i, s := range js.Steps {
		gx := min(pts[i].X, xMax)
		if diff := s[0] - gx; diff > 1e-9 || diff < -1e-9 || s[1] != pts[i].Ms {
			t.Fatalf("step %d: js (%v, %v), go (%v, %v)", i, s[0], s[1], gx, pts[i].Ms)
		}
	}
	g := rptHeatGrid(fx.Samples, fx.DurationSec)
	if g == nil {
		t.Fatal("no Go heatmap for the fixture")
	}
	if js.Heat.Cols != g.Cols || js.Heat.Rows != g.Rows || js.Heat.ColSec != g.BinSec || js.Heat.E0 != g.L0 || js.Heat.E1 != g.L1 || js.Heat.Max != g.Max || js.Heat.Plotted != g.N || js.Heat.Sum != g.N {
		t.Fatalf("heatmap: js %+v, go cols %d rows %d bin %v L %v-%v max %d n %d", js.Heat, g.Cols, g.Rows, g.BinSec, g.L0, g.L1, g.Max, g.N)
	}
}
