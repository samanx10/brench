package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/models"
)

// ciEnv points the GitHub Actions variables at temp files.
func ciEnv(t *testing.T, a *App, extra map[string]string) (summary, output string) {
	t.Helper()
	dir := t.TempDir()
	summary, output = filepath.Join(dir, "summary.md"), filepath.Join(dir, "output.txt")
	env := map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_STEP_SUMMARY": summary, "GITHUB_OUTPUT": output}
	for k, v := range extra {
		env[k] = v
	}
	a.getenv = func(k string) string { return env[k] }
	return summary, output
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func outputs(t *testing.T, p string) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(readFile(t, p)), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			t.Fatalf("bad output line %q", l)
		}
		m[k] = v
	}
	return m
}

func TestAnnotationLine(t *testing.T) {
	got := annotationLine("error", "brench SLO: p99, tail", "p99 312ms (want < 250ms)\n100% sure\r")
	want := "::error title=brench SLO%3A p99%2C tail::p99 312ms (want < 250ms)%0A100%25 sure%0D"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestCITargetsDetection(t *testing.T) {
	a, _, _, _ := testApp(t)
	if c := a.ciTargets("", false); c != (ciOut{}) {
		t.Fatalf("outside CI: %+v", c)
	}
	summary, output := ciEnv(t, a, nil)
	c := a.ciTargets("", false)
	if c.summary != summary || c.output != output || !c.annotate {
		t.Fatalf("in Actions: %+v", c)
	}
	if c := a.ciTargets("", true); c != (ciOut{}) {
		t.Fatal("--no-ci-output must turn everything off")
	}
	for _, v := range []string{"off", "0", "false", "NO"} {
		ciEnv(t, a, map[string]string{ciEnvOff: v})
		if c := a.ciTargets("", false); c != (ciOut{}) {
			t.Fatalf("%s=%s must turn everything off", ciEnvOff, v)
		}
	}
	summary, _ = ciEnv(t, a, nil)
	if c := a.ciTargets("", false, summary); c.summary != "" || c.output == "" {
		t.Fatalf("--md $GITHUB_STEP_SUMMARY must not be appended twice: %+v", c)
	}
	own := filepath.Join(t.TempDir(), "own.md")
	if c := a.ciTargets(own, false); c.summary != own {
		t.Fatalf("--github-summary wins: %+v", c)
	}
	// --github-summary works outside Actions too, without annotations.
	a.getenv = func(string) string { return "" }
	if c := a.ciTargets(own, false); c.summary != own || c.annotate || c.output != "" {
		t.Fatalf("outside Actions: %+v", c)
	}
}

func TestRunWritesGitHubCIOutput(t *testing.T) {
	srv := target(t)
	a, out, errb, _ := testApp(t)
	summary, output := ciEnv(t, a, nil)
	code := a.Main([]string{srv.URL, "-c", "2", "-d", "1s", "--allow-private", "--slo", "p99<0.0001ms", "--no-live"})
	if code != ExitAssertions {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if s := readFile(t, summary); !strings.Contains(s, "SLO") || !strings.Contains(s, "|") {
		t.Fatalf("summary:\n%s", s)
	}
	o := outputs(t, output)
	for _, k := range []string{"p50_ms", "p95_ms", "p99_ms", "rps", "error_rate", "requests"} {
		if o[k] == "" || strings.ContainsAny(o[k], "eE") {
			t.Errorf("output %s = %q", k, o[k])
		}
	}
	if o["slo_pass"] != "false" || o["exit_code"] != "1" || o["result"] != "fail" {
		t.Fatalf("outputs %v", o)
	}
	if !strings.Contains(errb.String(), "::error title=brench SLO::SLO missed: p99") {
		t.Fatalf("no SLO annotation in stderr:\n%s", errb)
	}
	if strings.Contains(out.String(), "::error") {
		t.Fatal("annotations must not go to stdout")
	}
}

func TestRunNoCIOutputFlag(t *testing.T) {
	srv := target(t)
	a, out, errb, _ := testApp(t)
	summary, output := ciEnv(t, a, nil)
	if code := a.Main([]string{srv.URL, "-c", "1", "-d", "1s", "--allow-private", "--no-ci-output", "--no-live"}); code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	for _, p := range []string{summary, output} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s written despite --no-ci-output", p)
		}
	}
}

// fastBaseline writes a baseline whose latency no real run can match.
func fastBaseline(t *testing.T, url string) string {
	t.Helper()
	r := models.FinalResult{SchemaVersion: 2, Latency: models.LatencyStats{P50: 0.0001, P95: 0.0001, P99: 0.0001}, Throughput: 1e7,
		Metrics: models.MetricsSnapshot{TotalRequests: 1000, SuccessfulRequests: 1000}}
	r.Test.Config = models.TestConfig{Method: "GET", URL: url, Workers: 1, DurationSeconds: 1}
	r.Test.Status = models.StatusCompleted
	p := filepath.Join(t.TempDir(), "fast.json")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := gate.Encode(f, gate.Baseline{Runs: []models.FinalResult{r}}); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunBaselineSaveCompareAndFail(t *testing.T) {
	srv := target(t)
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")

	// First run: no baseline yet, a note, and the run is saved.
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{srv.URL, "-c", "1", "-d", "1s", "--allow-private", "--no-live",
		"--baseline", base, "--save-baseline", base, "--fail-on-regression", "p99:10%"})
	if code != ExitOK || !strings.Contains(errb.String(), "no baseline at") {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if _, err := readBaselineFile(base); err != nil {
		t.Fatalf("saved baseline: %v", err)
	}

	// Second run: compared, reported, within a generous limit.
	a, out, errb, _ = testApp(t)
	jsonPath := filepath.Join(dir, "cur.json")
	code = a.Main([]string{srv.URL, "-c", "1", "-d", "1s", "--allow-private", "--no-live",
		"--baseline", base, "--fail-on-regression", "p99:5000%", "--json", jsonPath})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if !strings.Contains(out.String(), "p99 ") || !strings.Contains(out.String(), "vs baseline") {
		t.Fatalf("no baseline lines in the report:\n%s", out)
	}
	var res models.FinalResult
	if err := json.Unmarshal([]byte(readFile(t, jsonPath)), &res); err != nil {
		t.Fatal(err)
	}
	if res.Baseline == nil || res.Baseline.Source != "base.json" || len(res.Baseline.Metrics) != 5 || res.Baseline.Regressed {
		t.Fatalf("baseline block %+v", res.Baseline)
	}

	// Third run: against an impossibly fast baseline it regresses: exit 1,
	// JUnit failure, Markdown badge, annotation.
	a, out, errb, _ = testApp(t)
	summary, output := ciEnv(t, a, nil)
	junit := filepath.Join(dir, "out.xml")
	code = a.Main([]string{srv.URL, "-c", "1", "-d", "1s", "--allow-private", "--no-live",
		"--baseline", fastBaseline(t, srv.URL), "--fail-on-regression", "p50:10%", "--junit", junit})
	if code != ExitAssertions {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if !strings.Contains(readFile(t, junit), "regression vs baseline") {
		t.Fatal("JUnit has no baseline failure")
	}
	if s := readFile(t, summary); !strings.Contains(s, "regression vs baseline") || !strings.Contains(s, "**Baseline**") {
		t.Fatalf("summary:\n%s", s)
	}
	if o := outputs(t, output); o["baseline_regressed"] != "true" || o["exit_code"] != "1" {
		t.Fatalf("outputs %v", o)
	}
	if !strings.Contains(errb.String(), "::error title=brench baseline::p50 +") {
		t.Fatalf("no baseline annotation:\n%s", errb)
	}
}

func TestRunBaselineUsageErrors(t *testing.T) {
	srv := target(t)
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"hello":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{srv.URL, "--allow-private", "--fail-on-regression", "10%"},
		{srv.URL, "--allow-private", "--baseline", bad},
		{srv.URL, "--allow-private", "--baseline", bad, "--fail-on-regression", "p42:1%"},
		{"vs", srv.URL, srv.URL, "--allow-private", "--fail-on-regression", "10%"},
		{"gate", "--baseline", bad, "--current", bad, "--fail-on-regression", "10%"},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitUsage {
			t.Errorf("%v: exit %d, want 2\n%s", args, code, errb)
		}
	}
}

func TestGateWritesGitHubCIOutput(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, p50 float64) string {
		var runs []models.FinalResult
		for i := 0; i < 5; i++ {
			v := p50 * (1 + float64(i)*0.01)
			r := models.FinalResult{Latency: models.LatencyStats{P50: v, P95: v, P99: v}, Throughput: 1000 / v,
				Metrics: models.MetricsSnapshot{TotalRequests: 1000, SuccessfulRequests: 1000}}
			runs = append(runs, r)
		}
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := gate.Encode(f, gate.Baseline{Runs: runs}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	base, cur := write("base.json", 10), write("cur.json", 20)
	a, out, errb, _ := testApp(t)
	summary, output := ciEnv(t, a, nil)
	if code := a.Main([]string{"gate", "--baseline", base, "--current", cur}); code != ExitAssertions {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if s := readFile(t, summary); !strings.Contains(s, "brench gate") {
		t.Fatalf("summary:\n%s", s)
	}
	if o := outputs(t, output); o["gate_status"] != "fail" || o["regressed"] != "true" || o["exit_code"] != "1" {
		t.Fatalf("outputs %v", o)
	}
	if !strings.Contains(errb.String(), "::error title=brench gate::") {
		t.Fatalf("no gate annotation:\n%s", errb)
	}

	// --no-ci-output is a gate flag too, and works with --current.
	a, _, _, _ = testApp(t)
	summary, _ = ciEnv(t, a, nil)
	a.Main([]string{"gate", "--baseline", base, "--current", cur, "--no-ci-output"})
	if _, err := os.Stat(summary); err == nil {
		t.Fatal("summary written despite --no-ci-output")
	}
}

func TestRunWritesChecksPassRate(t *testing.T) {
	srv := target(t)
	a, out, errb, _ := testApp(t)
	_, output := ciEnv(t, a, nil)
	// Every response passes status=2xx and fails status=404: 50%.
	code := a.Main([]string{srv.URL, "-c", "1", "-d", "1s", "--allow-private", "--check", "status=2xx", "--check", "status=404", "--no-live"})
	if code != ExitAssertions { // status=404 fails on every response
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if o := outputs(t, output); o["checks_pass_rate"] != "50" {
		t.Fatalf("checks_pass_rate %q, want 50 (outputs %v)", o["checks_pass_rate"], o)
	}
	a, _, _, _ = testApp(t)
	_, output = ciEnv(t, a, nil)
	if code := a.Main([]string{srv.URL, "-c", "1", "-d", "1s", "--allow-private", "--no-live"}); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if o := outputs(t, output); o["checks_pass_rate"] != "" {
		t.Fatalf("checks_pass_rate %q without checks, want empty", o["checks_pass_rate"])
	}
}
