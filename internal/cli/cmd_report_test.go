package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const renderTestdata = "../render/testdata"

func TestReportWritesEveryOutput(t *testing.T) {
	for _, f := range []string{"run-constant", "vs-node-rust", "llm-ollama"} {
		t.Run(f, func(t *testing.T) {
			a, _, errb, _ := testApp(t)
			dir := t.TempDir()
			p := func(n string) string { return filepath.Join(dir, n) }
			code := a.Main([]string{"report", filepath.Join(renderTestdata, f+".json"),
				"--html", p("r.html"), "--svg", p("poster.svg"), "--og", p("og.svg"), "--badge", p("badge.svg"), "--md", p("s.md")})
			if code != ExitOK {
				t.Fatalf("exit %d: %s", code, errb)
			}
			// one line names what was written, as brench run -o does
			if want := "wrote " + p("r.html") + ", " + p("poster.svg"); !strings.Contains(errb.String(), want) || !strings.Contains(errb.String(), p("s.md")) {
				t.Errorf("stderr %q lacks %q", errb, want)
			}
			// SVGs are byte-identical to the render package's golden files (dark theme default).
			for name, golden := range map[string]string{"og.svg": f + ".og.dark.svg", "poster.svg": f + ".poster.dark.svg", "badge.svg": f + ".badge.svg"} {
				got, _ := os.ReadFile(p(name))
				want, err := os.ReadFile(filepath.Join(renderTestdata, "golden", golden))
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != string(want) {
					t.Errorf("%s differs from %s", name, golden)
				}
			}
			html, _ := os.ReadFile(p("r.html"))
			if !strings.HasPrefix(strings.ToLower(string(html)), "<!doctype html>") {
				t.Errorf("html output does not look like HTML: %.60s", html)
			}
			md, _ := os.ReadFile(p("s.md"))
			if len(md) < 100 {
				t.Errorf("markdown too short: %q", md)
			}
		})
	}
}

func TestReportLightTheme(t *testing.T) {
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"report", filepath.Join(renderTestdata, "vs-node-rust.json"), "--theme", "light", "--og", "-"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	want, _ := os.ReadFile(filepath.Join(renderTestdata, "golden", "vs-node-rust.og.light.svg"))
	if out.String() != string(want) {
		t.Error("--theme light --og - does not match the light golden file")
	}
}

func TestReportNoOutputsPrintsSummary(t *testing.T) {
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"report", filepath.Join(renderTestdata, "run-closed.json")}); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	assertContains(t, out.String(), "p99", "req/s")
	if strings.Contains(out.String(), "\x1b[") {
		t.Error("ANSI colour in a non-terminal summary")
	}

	a, out, _, _ = testApp(t)
	if code := a.Main([]string{"report", filepath.Join(renderTestdata, "vs-node-rust.json")}); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	assertContains(t, out.String(), "Rust is 2.6× faster at p99")
}

func TestReportShareDirAndRedaction(t *testing.T) {
	r := fixtureConstantRate()
	r.Test.Config.Headers = map[string]string{"Authorization": "Bearer sekrit-token", "X-Trace": "ok"}
	data, _ := json.Marshal(r)
	in := filepath.Join(t.TempDir(), "run.json")
	if err := os.WriteFile(in, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "share")
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"report", in, "--share-dir", dir}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	for _, name := range shareFiles {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s not written: %v", name, err)
		}
		if strings.Contains(string(b), "sekrit") {
			t.Errorf("%s leaks the Authorization header", name)
		}
	}
	if !strings.Contains(errb.String(), "badge.svg") {
		t.Errorf("stderr does not list the written files: %s", errb)
	}
}

func TestRunShareDir(t *testing.T) {
	srv := target(t)
	dir := filepath.Join(t.TempDir(), "out")
	a, _, errb, _ := testApp(t)
	code := a.Main([]string{"run", srv.URL, "--allow-private", "-c", "2", "-d", "1s", "-q", "--share-dir", dir})
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	for _, name := range shareFiles {
		if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Size() == 0 {
			t.Errorf("%s missing or empty: %v", name, err)
		}
	}
}

func TestReportUsageErrors(t *testing.T) {
	good := filepath.Join(renderTestdata, "run-closed.json")
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte(`{"hello":"world"}`), 0o644)
	cases := map[string][]string{
		"no input":     {"report"},
		"two inputs":   {"report", good, good},
		"bad theme":    {"report", good, "--theme", "neon"},
		"two stdouts":  {"report", good, "--og", "-", "--badge", "-"},
		"missing file": {"report", "does-not-exist.json"},
		"unknown json": {"report", bad},
		"unknown flag": {"report", good, "--nope"},
	}
	for name, args := range cases {
		a, _, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitUsage {
			t.Errorf("%s: exit %d, want %d (%s)", name, code, ExitUsage, errb)
		}
	}
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"help", "report"}); code != ExitOK || !strings.Contains(out.String(), "--share-dir") {
		t.Errorf("help report: %d %s", code, out)
	}
}
