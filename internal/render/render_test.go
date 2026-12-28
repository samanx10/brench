package render

import (
	"bytes"
	"encoding/xml"
	"flag"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata/golden")

func load(t *testing.T, name string) Doc {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	d, err := Decode(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return d
}

// artifacts renders every artifact of a document, keyed by golden file name.
func artifacts(base string, d Doc) map[string]string {
	out := map[string]string{}
	for _, theme := range Themes {
		o := Options{Theme: theme}
		switch d.Kind {
		case KindRun:
			out[base+".og."+theme+".svg"] = RunOG(*d.Run, o)
			out[base+".poster."+theme+".svg"] = RunPoster(*d.Run, o)
		case KindComparison:
			out[base+".og."+theme+".svg"] = VsOG(*d.Comparison, o)
			out[base+".poster."+theme+".svg"] = VsPoster(*d.Comparison, o)
		case KindLLM:
			out[base+".og."+theme+".svg"] = LLMOG(*d.LLM, o)
			out[base+".poster."+theme+".svg"] = LLMPoster(*d.LLM, o)
		}
	}
	switch d.Kind {
	case KindRun:
		out[base+".badge.svg"] = RunBadge(*d.Run)
	case KindComparison:
		out[base+".badge.svg"] = VsBadge(*d.Comparison)
	case KindLLM:
		out[base+".badge.svg"] = LLMBadge(*d.LLM)
	}
	return out
}

var fixtures = map[string]Kind{
	"run-constant.json":           KindRun,
	"run-closed.json":             KindRun,
	"vs-node-rust.json":           KindComparison,
	"vs-no-difference.json":       KindComparison,
	"vs-throughput-headline.json": KindComparison,
	"llm-ollama.json":             KindLLM,
}

func TestGolden(t *testing.T) {
	for file, kind := range fixtures {
		d := load(t, file)
		if d.Kind != kind {
			t.Fatalf("%s detected as %s, want %s", file, d.Kind, kind)
		}
		base := strings.TrimSuffix(file, ".json")
		for name, got := range artifacts(base, d) {
			path := filepath.Join("testdata", "golden", name)
			if *update {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s: %v (run go test ./internal/render -update)", name, err)
			}
			if string(want) != got {
				t.Errorf("%s differs from golden file; inspect, then run go test ./internal/render -update", name)
			}
		}
	}
}

// checkSVG asserts the output is well-formed XML and makes no external requests:
// no links, images, scripts, styles, event handlers or non-local url() references.
func checkSVG(t *testing.T, name, s string) {
	t.Helper()
	if !strings.HasPrefix(s, `<svg xmlns="http://www.w3.org/2000/svg"`) {
		t.Errorf("%s: missing svg root", name)
	}
	urlRe := regexp.MustCompile(`url\(([^)]*)\)`)
	dec := xml.NewDecoder(strings.NewReader(s))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("%s: not well-formed XML: %v", name, err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "script", "image", "foreignObject", "style", "a", "use", "iframe":
				t.Errorf("%s: forbidden element <%s>", name, el.Name.Local)
			}
			for _, a := range el.Attr {
				n := strings.ToLower(a.Name.Local)
				if n == "href" || strings.HasPrefix(n, "on") || n == "style" {
					t.Errorf("%s: forbidden attribute %s", name, a.Name.Local)
				}
				if n == "xmlns" {
					continue
				}
				for _, m := range urlRe.FindAllStringSubmatch(a.Value, -1) {
					if !strings.HasPrefix(m[1], "#") {
						t.Errorf("%s: external url(%s)", name, m[1])
					}
				}
			}
		case xml.ProcInst, xml.Directive:
			t.Errorf("%s: unexpected %T", name, el)
		}
	}
}

func TestWellFormedAndSelfContained(t *testing.T) {
	for file := range fixtures {
		d := load(t, file)
		for name, s := range artifacts(strings.TrimSuffix(file, ".json"), d) {
			checkSVG(t, name, s)
		}
	}
}

const hostile = `<script>alert("x")</script> & 'q' ]]> <!-- --> <a href="x">`

func TestEscapesEveryUserString(t *testing.T) {
	run := load(t, "run-constant.json").Run
	run.Test.Config.Name = hostile
	run.Test.Config.URL = "https://user:pass@api.example.com/v1/items?token=secret&x=<y>#frag"
	run.Environment.BrenchVersion = `"><script>`

	cmp := load(t, "vs-node-rust.json").Comparison
	cmp.Name = hostile
	cmp.A.Label = hostile
	cmp.B.Label = `B"onload="x`
	cmp.A.Target = "https://a.example/x?key=secret"
	cmp.Verdict = hostile

	llm := load(t, "llm-ollama.json").LLM
	llm.Config.Model = hostile
	llm.Verdict = hostile
	llm.Config.BaseURL = "https://user:pw@llm.example/v1?api_key=secret"

	all := map[string]string{}
	for k, v := range artifacts("run", Doc{Kind: KindRun, Run: run}) {
		all[k] = v
	}
	for k, v := range artifacts("vs", Doc{Kind: KindComparison, Comparison: cmp}) {
		all[k] = v
	}
	for k, v := range artifacts("llm", Doc{Kind: KindLLM, LLM: llm}) {
		all[k] = v
	}
	all["badge"] = Badge(hostile, hostile, `red" onload="x`)
	for name, s := range all {
		checkSVG(t, name, s)
		for _, leak := range []string{"<script", "secret", "pass@", "pw@", `onload="`, "]]>", "<a ", "<!--"} {
			if strings.Contains(s, leak) {
				t.Errorf("%s leaks %q", name, leak)
			}
		}
	}
}

func TestDecodeDetectsKinds(t *testing.T) {
	cases := map[string]Kind{
		`{"schemaVersion":2,"test":{"id":"x"},"latency":{}}`:                        KindRun,
		`{"id":"x","status":"completed","result":{"test":{"id":"x"},"latency":{}}}`: KindRun,
		`{"a":{},"b":{},"metrics":[]}`:                                              KindComparison,
		`{"levels":[],"config":{"model":"m"}}`:                                      KindLLM,
	}
	for in, want := range cases {
		d, err := Decode([]byte(in))
		if err != nil || d.Kind != want {
			t.Errorf("Decode(%s) = %v, %v; want %s", in, d.Kind, err, want)
		}
	}
	for _, bad := range []string{`[]`, `{"foo":1}`, `not json`, `{"schemaVersion":2,"runs":[]}`} {
		if _, err := Decode([]byte(bad)); err == nil {
			t.Errorf("Decode(%s): want error", bad)
		}
	}
}

func TestBadgeColours(t *testing.T) {
	r := *load(t, "run-closed.json").Run
	r.Assertions = nil
	if _, _, c := RunBadgeText(r); c != BadgeNeutral {
		t.Errorf("no assertions: colour %s, want neutral (never green without a passed assertion)", c)
	}
	r.Assertions = &models.AssertionResult{Passed: true}
	if _, _, c := RunBadgeText(r); c != BadgePass {
		t.Errorf("passed: colour %s", c)
	}
	r.Assertions = &models.AssertionResult{Passed: false}
	if _, _, c := RunBadgeText(r); c != BadgeFail {
		t.Errorf("failed: colour %s", c)
	}
	_, msg, _ := RunBadgeText(r)
	if !strings.HasPrefix(msg, "p99 ") || !strings.Contains(msg, " rps") {
		t.Errorf("message %q", msg)
	}
}

func TestVsHeadline(t *testing.T) {
	v := buildVsView(*load(t, "vs-node-rust.json").Comparison)
	if v.verdictSentence != "Rust is 2.6× faster at p99" {
		t.Errorf("verdict %q", v.verdictSentence)
	}
	if !strings.Contains(v.statLine, "95% CI 2.5×–2.8×") || !strings.Contains(v.statLine, "p = 0.002") {
		t.Errorf("stat line %q", v.statLine)
	}
	n := buildVsView(*load(t, "vs-no-difference.json").Comparison)
	if n.head.winner != "" || !strings.HasPrefix(n.verdictSentence, "No significant difference") {
		t.Errorf("no-difference verdict %q", n.verdictSentence)
	}
	// B failed every request: the comparison's own verdict, as the terminal
	// prints it, not "no significant difference" on the latency of errors
	f := *load(t, "vs-no-difference.json").Comparison
	f.Winner = ""
	f.Verdict = "No winner: B failed 100% of requests (A 0%); latency of failed requests is not comparable."
	if fv := buildVsView(f); fv.verdictSentence != f.Verdict || fv.statLine != "" {
		t.Errorf("failed-side verdict %q (%q)", fv.verdictSentence, fv.statLine)
	}
	// throughput: B has ~2.9x the throughput of A
	for _, b := range v.bars {
		if b.m.Name == "throughput" && (b.winner != "b" || fmtFactor(b.factor) != "2.9×") {
			t.Errorf("throughput read %+v", b)
		}
	}
	// A winning a latency metric flips the factor the other way.
	m := readMetric(models.VsMetric{Name: "p99", Unit: "ms", LowerIsBetter: true, A: 5, B: 10, Ratio: 2, CILow: 1.8, CIHigh: 2.2, P: 0.001, Significant: true, Better: "a"})
	if m.winner != "a" || fmtFactor(m.factor) != "2.0×" || fmtFactor(m.ciLo) != "1.8×" || fmtFactor(m.ciHi) != "2.2×" {
		t.Errorf("A-wins read %+v", m)
	}
}

func TestDisplayTarget(t *testing.T) {
	cases := map[string]string{
		"https://user:pw@api.example.com/v1/items?token=x#f": "api.example.com/v1/items",
		"http://127.0.0.1:8080/":                             "127.0.0.1:8080",
		"":                                                   "",
		"not a url?x=1":                                      "not a url",
	}
	for in, want := range cases {
		if got := displayTarget(in); got != want {
			t.Errorf("displayTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDeterministic(t *testing.T) {
	d := load(t, "run-constant.json")
	a, b := RunPoster(*d.Run, Options{}), RunPoster(*d.Run, Options{})
	if !bytes.Equal([]byte(a), []byte(b)) {
		t.Fatal("RunPoster is not deterministic")
	}
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (run go test ./internal/render -update)", name, err)
	}
	if string(want) != got {
		t.Errorf("%s differs from golden file; inspect, then run go test ./internal/render -update", name)
	}
}

// The HTML reports of comparisons and LLM runs are internal/server's
// (RenderCompareReport, RenderLLMReport); this package writes Markdown.
func TestMarkdownGolden(t *testing.T) {
	for _, f := range []string{"vs-node-rust", "vs-no-difference", "llm-ollama"} {
		d := load(t, f+".json")
		var md bytes.Buffer
		var err error
		if d.Kind == KindComparison {
			err = VsMarkdown(&md, *d.Comparison)
		} else {
			err = LLMMarkdown(&md, *d.LLM)
		}
		if err != nil {
			t.Fatal(err)
		}
		golden(t, f+".md", md.String())
	}
}

func TestMarkdownEscapes(t *testing.T) {
	c := *load(t, "vs-node-rust.json").Comparison
	c.A.Label = "a|b<script>"
	var b bytes.Buffer
	if err := VsMarkdown(&b, c); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "<script>") || !strings.Contains(b.String(), `a\|b`) {
		t.Errorf("markdown not escaped:\n%s", b.String())
	}
}

// A ratio that is not significant must never be the headline: the big text
// says there is no significant difference and the ratio stays in the stat line.
func TestVsNonSignificantRatioIsNotTheHeadline(t *testing.T) {
	c := *load(t, "vs-no-difference.json").Comparison
	c.Metrics = append([]models.VsMetric(nil), c.Metrics...)
	for i := range c.Metrics {
		if c.Metrics[i].Name == "p99" {
			c.Metrics[i].A, c.Metrics[i].B, c.Metrics[i].Ratio = 10, 19, 1.9
			c.Metrics[i].CILow, c.Metrics[i].CIHigh = 0.6, 4.1
			c.Metrics[i].Significant, c.Metrics[i].Better = false, ""
		}
	}
	for _, svg := range []string{VsPoster(c, Options{Theme: "dark"}), VsOG(c, Options{Theme: "dark"})} {
		if !strings.Contains(svg, "No significant difference") {
			t.Fatalf("headline must say no significant difference")
		}
		if n, ok := strings.Count(svg, "1.9×"), strings.Count(svg, "ratio 1.9×"); n != ok {
			t.Errorf("non-significant ratio shown outside the stat line (%d of %d)", n-ok, n)
		}
	}
}

// The mark on posters, cards and PNGs is the trace glyph the web UI and
// favicon use, not the old bar chart.
func TestWordmarkIsTheTraceMark(t *testing.T) {
	p := Options{Theme: "dark"}.palette()
	c := newCanvas(400, 100, p, "t", "d")
	before := strings.Count(c.b.String(), "<rect")
	c.wordmark(20, 60, 30)
	svg := c.b.String()
	if !strings.Contains(svg, "<polyline") || strings.Count(svg, "<rect") != before || !strings.Contains(svg, `stroke="`+p.accent+`"`) {
		t.Fatalf("wordmark is not the trace mark:\n%s", svg)
	}
	pts := svg[strings.Index(svg, `points="`)+8:]
	if n := len(strings.Fields(pts[:strings.Index(pts, `"`)])); n != 6 {
		t.Errorf("trace mark has %d points, want 6", n)
	}
	img, err := Rasterize(c.String())
	if err != nil {
		t.Fatal(err)
	}
	// The peak of the trace (glyph x=10) is painted in the mark's column.
	painted := false
	for y := 20; y < 60; y++ {
		if img.At(29, y) != img.At(5, 5) {
			painted = true
		}
	}
	if !painted {
		t.Error("PNG rasterizer did not paint the trace mark")
	}
}

// The poster headline must lead with the metric the verdict was decided on:
// p99 here is not significant, throughput is, so the poster says throughput.
func TestVsHeadlineFollowsVerdictMetric(t *testing.T) {
	d := load(t, "vs-throughput-headline.json")
	v := buildVsView(*d.Comparison)
	if v.head == nil || v.head.m.Name != "throughput" || v.head.winner != "b" {
		t.Fatalf("head = %+v, want significant throughput won by b", v.head)
	}
	if !strings.Contains(v.verdictSentence, "the throughput") {
		t.Errorf("verdict %q", v.verdictSentence)
	}
	d = load(t, "vs-no-difference.json")
	if v := buildVsView(*d.Comparison); v.head == nil || v.head.m.Name != "p99" || !strings.HasPrefix(v.verdictSentence, "No significant difference at p99") {
		t.Errorf("no-difference head = %+v, verdict %q", v.head, v.verdictSentence)
	}
}

func TestFmtPNeverRoundsAcrossAlpha(t *testing.T) {
	for p, want := range map[float64]string{0.0531: "p = 0.053", 0.0499: "p = 0.049", 0.0004: "p < 0.001", 0.41: "p = 0.41"} {
		if got := fmtP(p); got != want {
			t.Errorf("fmtP(%v) = %q, want %q", p, got, want)
		}
	}
}
