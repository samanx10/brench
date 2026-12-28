package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestSplitVsArgs(t *testing.T) {
	o, rest, err := splitVsArgs([]string{
		"http://a/", "-c", "5", "--rounds", "4", "--round=3s", "-H", "X-Key: http://not-a-target",
		"--label-a", "node", "--label-b=rust", "--allow-private", "http://b/", "--alpha", "0.01", "--min-change", "10%",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(o.targets, " ") != "http://a/ http://b/" {
		t.Fatalf("targets %q", o.targets)
	}
	if o.rounds != 4 || o.roundSec != 3 || o.labelA != "node" || o.labelB != "rust" || o.alpha != 0.01 || o.minChange != 0.1 {
		t.Fatalf("options %+v", o)
	}
	if got := strings.Join(rest, " "); got != "-c 5 -H X-Key: http://not-a-target --allow-private" {
		t.Fatalf("rest %q", got)
	}
	if _, _, err := splitVsArgs([]string{"http://a/", "http://b/", "--junit", "x.xml"}); err == nil {
		t.Fatal("--junit accepted")
	}
	if _, _, err := splitVsArgs([]string{"--rounds"}); err == nil {
		t.Fatal("missing value accepted")
	}
}

func TestSplitVsArgsUntilConfident(t *testing.T) {
	cases := []struct {
		args  []string
		until bool
		max   int
		rest  string
		err   string
	}{
		{[]string{"http://a/", "http://b/", "--until-confident"}, true, 0, "", ""},
		{[]string{"--until-confident", "http://a/", "--max-rounds", "20", "http://b/", "-c", "2"}, true, 20, "-c 2", ""},
		{[]string{"http://a/", "http://b/", "--until-confident=false", "--max-rounds=12"}, false, 12, "", ""},
		{[]string{"http://a/", "http://b/", "--until-confident=maybe"}, false, 0, "", "--until-confident"},
		{[]string{"http://a/", "http://b/", "--max-rounds", "x"}, false, 0, "", "the most rounds per side"},
	}
	for _, c := range cases {
		o, rest, err := splitVsArgs(c.args)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%v: err %v, want %q", c.args, err, c.err)
			}
			continue
		}
		if err != nil || o.untilConf != c.until || o.maxRounds != c.max || strings.Join(rest, " ") != c.rest || len(o.targets) != 2 {
			t.Errorf("%v: %+v rest %q err %v", c.args, o, rest, err)
		}
	}
}

func TestVsUntilConfidentUsageErrors(t *testing.T) {
	for args, want := range map[string]string{
		"--max-rounds 20":                     "--max-rounds needs --until-confident",
		"--until-confident --max-rounds 4":    "--max-rounds 4 is out of range: use 6-100",
		"--until-confident --max-rounds 1000": "out of range",
	} {
		a, _, errb, _ := testApp(t)
		argv := append([]string{"vs", "http://127.0.0.1:1/", "http://127.0.0.1:2/", "--allow-private"}, strings.Fields(args)...)
		if code := a.Main(argv); code != ExitUsage || !strings.Contains(errb.String(), want) {
			t.Errorf("%s: exit %d, stderr %s", args, code, errb.String())
		}
	}
}

func TestVsUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"vs", "http://127.0.0.1:1/"},
		{"vs", "http://127.0.0.1:1/", "http://127.0.0.1:2/", "--rounds", "x"},
		{"vs", "http://127.0.0.1:1/", "http://127.0.0.1:2/"}, // private without --allow-private
		{"vs", "http://127.0.0.1:1/", "http://127.0.0.1:2/", "--allow-private", "--label-a", "x", "--label-b", "x"},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitUsage {
			t.Errorf("%v: exit %d, stderr %s", args, code, errb.String())
		}
	}
}

func TestVsHelp(t *testing.T) {
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"help", "vs"}); code != ExitOK || !strings.Contains(out.String(), "brench vs URL_A URL_B") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

// A real `brench vs` through the CLI: report, JSON and Markdown, exit 0.
func TestVsRealRunWritesOutputs(t *testing.T) {
	if testing.Short() {
		t.Skip("real 6 s comparison")
	}
	mk := func(d time.Duration) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(d)
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("ok"))
		}))
		t.Cleanup(s.Close)
		return s
	}
	fast, slow := mk(0), mk(30*time.Millisecond)
	dir := t.TempDir()
	jsonPath, mdPath := filepath.Join(dir, "vs.json"), filepath.Join(dir, "vs.md")
	htmlPath, csvPath, roundsPath := filepath.Join(dir, "vs.html"), filepath.Join(dir, "vs.csv"), filepath.Join(dir, "out", "vs.rounds.csv")
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"vs", fast.URL, slow.URL, "--allow-private", "-c", "2", "--rounds", "3", "--round", "1s",
		"--label-a", "fast", "--label-b", "slow", "-H", "Authorization: Bearer secret", "--json", jsonPath, "--md", mdPath, "--share-dir", filepath.Join(dir, "share"),
		"--html", htmlPath, "--csv", csvPath, "-o", roundsPath})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb.String())
	}
	report := out.String()
	for _, want := range []string{"brench vs", "Verdict", "p99", "throughput", "Rounds", "B,A"} {
		if !strings.Contains(report, want) {
			t.Errorf("report misses %q:\n%s", want, report)
		}
	}
	for _, line := range strings.Split(report, "\n") {
		if n := len([]rune(line)); n > 80 {
			t.Errorf("line over 80 columns (%d): %q", n, line)
		}
	}
	// Three rounds cannot reach p < 0.05: the verdict says so instead of guessing.
	if !strings.Contains(report, "use more rounds") {
		t.Errorf("3-round verdict should explain the limit:\n%s", report)
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret") {
		t.Fatal("auth header written to the JSON report")
	}
	var c models.Comparison
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c.Status != models.StatusCompleted || len(c.A.Rounds) != 3 || len(c.B.Rounds) != 3 || len(c.Metrics) != 6 {
		t.Fatalf("comparison %+v", c)
	}
	if c.A.Result.Environment == nil || c.A.Result.Environment.BrenchVersion != "v0.0.0-test" {
		t.Fatalf("environment %+v", c.A.Result.Environment)
	}
	for _, name := range shareFiles {
		b, err := os.ReadFile(filepath.Join(dir, "share", name))
		if err != nil || len(b) == 0 || strings.Contains(string(b), "secret") {
			t.Errorf("--share-dir %s: %v (%d bytes)", name, err, len(b))
		}
	}
	md, _ := os.ReadFile(mdPath)
	if !strings.Contains(string(md), "### brench vs: fast vs slow") || !strings.Contains(string(md), "| p99 |") {
		t.Fatalf("markdown:\n%s", md)
	}
	// --html: the comparison report (the same file --share-dir writes)
	page, _ := os.ReadFile(htmlPath)
	shared, _ := os.ReadFile(filepath.Join(dir, "share", "report.html"))
	if !strings.Contains(string(page), "brench vs report") || !strings.Contains(string(page), "Round by round") || strings.Contains(string(page), "secret") ||
		!strings.Contains(string(shared), "brench vs report") {
		t.Errorf("--html report:\n%.400s", page)
	}
	// --csv: one row per metric; -o FILE.rounds.csv: one per round and side
	for path, rows := range map[string]int{csvPath: 7, roundsPath: 7} {
		b, err := os.ReadFile(path)
		if n := strings.Count(string(b), "\n"); err != nil || n != rows {
			t.Errorf("%s: %v, %d lines:\n%s", path, err, n, b)
		}
	}
	if b, _ := os.ReadFile(roundsPath); !strings.HasPrefix(string(b), "side,label,round,") || !strings.Contains(string(b), "b,slow,3,") {
		t.Errorf("rounds csv:\n%s", b)
	}
}

// vs takes run's output flags: -o FORMAT, -o FILE, --html, --csv.
func TestVsOutputTargets(t *testing.T) {
	fixed := func(json, md, html, csv string) []outputTarget {
		return []outputTarget{{"--json", "json", json}, {"--md", "md", md}, {"--html", "html", html}, {"--csv", "csv", csv}}
	}
	for _, c := range []struct {
		fixed  []outputTarget
		o      string
		set    bool
		want   string
		quiet  bool
		failed bool
	}{
		{fixed("", "", "", ""), "html", true, "html:-", false, false},
		{fixed("", "", "", ""), "csv:rounds", true, "csv:rounds:-", false, false},
		{fixed("", "", "", ""), "r.ROUNDS.csv", true, "csv:rounds:r.ROUNDS.csv", false, false},
		{fixed("a.json", "", "r.html", ""), "m.csv", true, "json:a.json html:r.html csv:m.csv", false, false},
		{fixed("", "", "", ""), "quiet", true, "", true, false},
		{fixed("", "", "", ""), "text", true, "", false, false},
		{fixed("-", "", "", ""), "md", true, "", false, true}, // two to stdout
		{fixed("", "", "", ""), "report.pdf", true, "", false, true},
		{fixed("", "", "", ""), "csv:steps", true, "", false, true},
	} {
		ts, quiet, err := docTargets(c.fixed, c.o, c.set, vsOutputFormats, true, vsOutputUsage)
		if (err != nil) != c.failed {
			t.Errorf("-o %q: err %v", c.o, err)
			continue
		}
		var got []string
		for _, t := range ts {
			got = append(got, t.format+":"+t.path)
		}
		if !c.failed && (strings.Join(got, " ") != c.want || quiet != c.quiet) {
			t.Errorf("-o %q: %q quiet=%v, want %q quiet=%v", c.o, got, quiet, c.want, c.quiet)
		}
	}
	// llm has no rounds table: FILE.rounds.csv is just a CSV
	ts, _, err := docTargets(nil, "x.rounds.csv", true, llmOutputFormats, false, llmOutputUsage)
	if err != nil || len(ts) != 1 || ts[0].format != "csv" {
		t.Errorf("llm -o x.rounds.csv: %v %v", ts, err)
	}
	if _, _, err := docTargets(nil, "quiet", true, llmOutputFormats, false, llmOutputUsage); err == nil {
		t.Error("llm -o quiet accepted")
	}
	// vs refuses -o bad before running anything
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"vs", "http://a.example/", "http://b.example/", "-o", "x.pdf"}); code != ExitUsage || !strings.Contains(errb.String(), "csv:rounds") {
		t.Errorf("vs -o x.pdf: exit %d %s", code, errb)
	}
}

// --dry-run promises to send nothing and --once one request: vs and gate
// ran a whole comparison with them before, so they are refused.
func TestVsAndGateRefuseDryRunAndOnce(t *testing.T) {
	srv := target(t)
	for _, f := range []string{"--dry-run", "--once", "--debug"} {
		usage(t, "is a brench run flag", "vs", srv.URL, srv.URL+"/x", "--allow-private", "--round", "1s", "--rounds", "3", f)
		usage(t, "is a brench run flag", "gate", "--baseline-target", srv.URL, srv.URL, "--allow-private", "-d", "1s", f)
	}
}

// --agents on vs and gate said "unknown flag --agents (did you mean
// --agents?)". (find takes --agents.)
func TestAgentsFlagOutsideRun(t *testing.T) {
	usage(t, "this command runs on this machine only", "vs", "http://a.example/", "http://b.example/", "--agents", "127.0.0.1:1")
	usage(t, "this command runs on this machine only", "gate", "--baseline-target", "http://a.example/", "http://b.example/", "--agents", "127.0.0.1:1")
}

// Completions leave out a refused flag's aliases too: vs, gate and find
// refuse --once, so --debug (the same flag) is not offered either.
func TestCompletionsDropRefusedAliases(t *testing.T) {
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"completion", "bash"}); code != ExitOK {
		t.Fatal(code)
	}
	for _, l := range strings.Split(out.String(), "\n") {
		for _, cmd := range []string{"    vs)", "    gate)", "    find)"} {
			if strings.HasPrefix(l, cmd) && (strings.Contains(l, " --debug ") || strings.Contains(l, " --once ")) {
				t.Errorf("%s still completes --once/--debug: %s", cmd, l)
			}
		}
	}
}

// brench curl --allow-private URL -H ...: without -- every word is curl's,
// and "remove it and try again" was the only advice for a flag the user needs.
func TestCurlNamesABrenchFlagInTheCurlCommand(t *testing.T) {
	usage(t, "--allow-private is a brench flag: put brench flags before --", "curl", "--allow-private", "-n", "5", "http://127.0.0.1:1/", "-H", "X: y")
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"curl", "http://127.0.0.1:1/", "--frobnicate"}); code != ExitUsage || strings.Contains(errb.String(), "is a brench flag") {
		t.Errorf("exit %d: %s", code, errb)
	}
}

// An explicit --rounds 0 (or --round 0) silently ran the defaults: 6
// rounds of 10 s per side, two minutes of load.
func TestVsRefusesZeroRounds(t *testing.T) {
	for _, f := range [][]string{{"--rounds", "0"}, {"--round", "0"}, {"--max-rounds", "0", "--until-confident"}, {"--rounds=-2"}} {
		usage(t, "invalid value", append([]string{"vs", "http://a.example/", "http://b.example/"}, f...)...)
	}
}

// --rounds 1 or 2 ran every round, then said 3 a side are needed to
// compare: it is refused before any load is sent. With --until-confident
// it is the rounds per look, so a small number is fine there.
func TestVsRefusesTooFewRounds(t *testing.T) {
	for _, n := range []string{"1", "2"} {
		usage(t, "--rounds "+n+" is too few to compare: use 3 or more", "vs", "http://127.0.0.1:1/a", "http://127.0.0.1:1/b", "--allow-private", "--rounds", n)
	}
}
