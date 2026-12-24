package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/models"
)

func writeGateFile(t *testing.T, dir, name string, p50 float64, n int) string {
	t.Helper()
	var b gate.Baseline
	for i := 0; i < n; i++ {
		v := p50 * (1 + 0.01*float64(i%3-1))
		b.Runs = append(b.Runs, models.FinalResult{
			SchemaVersion: 2,
			Test:          models.Test{Config: models.TestConfig{URL: "http://127.0.0.1:18120/", Method: "GET"}},
			Latency:       models.LatencyStats{P50: v, P95: v * 1.2, P99: v * 1.5},
			Throughput:    1000, SuccessRate: 100,
			Metrics: models.MetricsSnapshot{TotalRequests: 100},
		})
	}
	p := filepath.Join(dir, name)
	var buf bytes.Buffer
	if err := gate.Encode(&buf, b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func gateApp() (*App, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	a := New(BuildInfo{Version: "test"}, &out, &errb)
	a.getenv = func(string) string { return "" }
	return a, &out, &errb
}

func TestGateFiles(t *testing.T) {
	dir := t.TempDir()
	base := writeGateFile(t, dir, "base.json", 10, 6)
	same := writeGateFile(t, dir, "same.json", 10.02, 6)
	slow := writeGateFile(t, dir, "slow.json", 12, 6)
	md := filepath.Join(dir, "c.md")
	js := filepath.Join(dir, "c.json")

	a, out, errb := gateApp()
	if code := a.Main([]string{"gate", "--baseline", base, "--current", same}); code != ExitOK {
		t.Fatalf("same: exit %d\n%s%s", code, out, errb)
	}
	if !strings.Contains(out.String(), "PASS") {
		t.Fatalf("same: %s", out)
	}

	a, out, errb = gateApp()
	code := a.Main([]string{"gate", "--baseline=" + base, "--current", slow, "--md", md, "--json", js, "--max-regression", "10%"})
	if code != ExitAssertions {
		t.Fatalf("slow: exit %d\n%s%s", code, out, errb)
	}
	mdb, _ := os.ReadFile(md)
	if !strings.HasPrefix(string(mdb), gate.CommentMarker) || !strings.Contains(string(mdb), "FAIL") {
		t.Fatalf("md: %s", mdb)
	}
	var rep gate.Report
	jb, _ := os.ReadFile(js)
	if err := json.Unmarshal(jb, &rep); err != nil || !rep.Regressed {
		t.Fatalf("json: %v %s", err, jb)
	}

	// --max-regression above the change passes.
	a, _, _ = gateApp()
	if code := a.Main([]string{"gate", "--baseline", base, "--current", slow, "--max-regression", "0.3"}); code != ExitOK {
		t.Fatalf("30%% threshold: exit %d", code)
	}

	// Markdown to stdout moves the text report to stderr.
	a, out, errb = gateApp()
	a.Main([]string{"gate", "--baseline", base, "--current", slow, "--md", "-", "--max-regression", "10%"})
	if !strings.HasPrefix(out.String(), gate.CommentMarker) || !strings.Contains(errb.String(), "brench gate  FAIL") {
		t.Fatalf("stdout md:\n%s\nstderr:\n%s", out, errb)
	}
}

func TestGateBaselineURL(t *testing.T) {
	dir := t.TempDir()
	base := writeGateFile(t, dir, "base.json", 10, 5)
	slow := writeGateFile(t, dir, "slow.json", 15, 5)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/base.json" {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, base)
	}))
	defer srv.Close()
	a, out, errb := gateApp()
	if code := a.Main([]string{"gate", "--baseline-url", srv.URL + "/base.json", "--current", slow}); code != ExitAssertions {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	a, _, errb = gateApp()
	if code := a.Main([]string{"gate", "--baseline-url", srv.URL + "/nope", "--current", slow}); code != ExitUsage || !strings.Contains(errb.String(), "HTTP 404") {
		t.Fatalf("404: exit %d %s", code, errb)
	}
}

func TestGateUsageErrors(t *testing.T) {
	dir := t.TempDir()
	base := writeGateFile(t, dir, "base.json", 10, 5)
	cases := [][]string{
		{"gate"},
		{"gate", "--current", base},
		{"gate", "--baseline", base},
		{"gate", "--baseline", base, "--current", base, "http://127.0.0.1:1/"},
		{"gate", "--save-baseline", "x.json", "--baseline", base, "http://127.0.0.1:1/"},
		{"gate", "--baseline", base, "--current", base, "--alpha", "2"},
		{"gate", "--baseline", base, "--current", base, "--runs", "0"},
		{"gate", "--baseline", base, "--current", base, "--max-regression", "abc"},
		{"gate", "--baseline", filepath.Join(dir, "missing.json"), "--current", base},
		{"gate", "--baseline", base, "--current", base, "--json", "-", "--md", "-"},
		{"gate", "--baseline", base, "--runs"},
	}
	for _, c := range cases {
		a, _, errb := gateApp()
		if code := a.Main(c); code != ExitUsage {
			t.Errorf("%v: exit %d, want 2 (%s)", c, code, errb)
		}
	}
	a, out, _ := gateApp()
	if code := a.Main([]string{"help", "gate"}); code != ExitOK || !strings.Contains(out.String(), "--save-baseline") {
		t.Fatalf("help gate: %d", code)
	}
}

// TestGateRealRuns saves a baseline from a real local server, then gates the
// same route (pass) and a slower route (fail).
func TestGateRealRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("real runs")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(20 * time.Millisecond)
		} else {
			time.Sleep(5 * time.Millisecond)
		}
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	dir := t.TempDir()
	run := func(args ...string) (int, string) {
		a, out, errb := gateApp()
		code := a.Main(append([]string{"gate"}, args...))
		return code, out.String() + errb.String()
	}
	flags := []string{"-c", "4", "-d", "1s", "--allow-private", "--quiet"}
	// Same reasoning as TestGateInterleavedRealRuns: tail percentiles of 1 s
	// runs scatter more than 25% under load; 4x slower clears 50% by far.
	// Gate on p50 only: one metric needs 4 runs per side (the default three
	// need 5 after the Holm correction), and p50 is what a slower route moves.
	gateFlags := []string{"--max-regression", "50%", "--metrics", "p50"}

	// The real-runs path: brench gate runs the benchmark --runs times.
	runsFile := filepath.Join(dir, "runs.json")
	if code, s := run(append([]string{"--save-baseline", runsFile, srv.URL + "/fast", "--runs", "2"}, flags...)...); code != ExitOK {
		t.Fatalf("save: %d %s", code, s)
	}
	if b, err := readBaselineFile(runsFile); err != nil || len(b.Runs) != 2 {
		t.Fatalf("saved baseline: %v, %d runs, want 2", err, len(b.Runs))
	}

	// The verdicts. A sequential gate (all baseline runs, then all current
	// runs) false-fails when the machine gets busier between the two phases:
	// that drift, not the gate's statistics, is what made the "same route"
	// check flaky under a loaded test suite. Measuring the runs in ABBA order
	// gives both sides the same share of any drift, so only a real
	// difference between the routes can show up.
	measure := func(name, route string) string {
		p := filepath.Join(dir, name+".json")
		if code, s := run(append([]string{"--save-baseline", p, srv.URL + route, "--runs", "1"}, flags...)...); code != ExitOK {
			t.Fatalf("save %s: %d %s", name, code, s)
		}
		return p
	}
	verdict := func(route string) (int, string) {
		var args []string
		for i, side := range []string{"b", "c", "c", "b", "b", "c", "c", "b"} {
			if side == "b" {
				args = append(args, "--baseline", measure(fmt.Sprintf("%s%d", side, i), "/fast"))
			} else {
				args = append(args, "--current", measure(fmt.Sprintf("%s%d", side, i), route))
			}
		}
		return run(append(args, gateFlags...)...)
	}
	if code, s := verdict("/fast"); code != ExitOK {
		t.Fatalf("same route: %d %s", code, s)
	}
	// The slow route fails, or a starved machine makes it too noisy to
	// judge; it must never pass.
	if code, s := verdict("/slow"); code != ExitAssertions && (code != ExitOK || !strings.Contains(s, "TOO NOISY TO JUDGE")) {
		t.Fatalf("slow route: %d %s", code, s)
	} else if code == ExitOK {
		t.Logf("busy machine: the slow route was too noisy to judge")
	}
}

func TestGateInterleavedUsage(t *testing.T) {
	dir := t.TempDir()
	base := writeGateFile(t, dir, "base.json", 10, 5)
	u := "http://127.0.0.1:1/"
	cases := [][]string{
		{"gate", "--baseline-target", u},
		{"gate", "--baseline-target", u, "--baseline", base, u},
		{"gate", "--baseline-target", u, "--current", base},
		{"gate", "--baseline-target", u, "--save-baseline", "x.json", u},
		{"gate", "--baseline-target", u, "--runs", "5", u},
		{"gate", "--baseline-target", u, "--rounds", "5", u},
		{"gate", "--baseline-target", u, "--current-target", u, u},
		{"gate", "--baseline", base, "--rounds", "6", u},
		{"gate", "--baseline", base, "--current-target", u},
		{"gate", "--baseline-target", u, "--max-noise", "x", u},
		{"gate", "--baseline-target", u, "--fail-on-noise=maybe", u},
		// private address without --allow-private
		{"gate", "--baseline-target", u, u},
	}
	for _, c := range cases {
		a, _, errb := gateApp()
		if code := a.Main(c); code != ExitUsage {
			t.Errorf("%v: exit %d, want 2 (%s)", c, code, errb)
		}
	}
	g, err := parseGateArgs([]string{"--baseline-target", u, u})
	if err != nil || g.rounds != 8 || g.opts.MaxRegression != gate.DefaultInterleavedMaxRegression {
		t.Fatalf("interleaved defaults: %+v %v", g, err)
	}
	// One gated metric needs fewer rounds; five need more.
	if g, err := parseGateArgs([]string{"--baseline-target", u, "--metrics", "p50", "--rounds", "6", u}); err != nil || g.rounds != 6 || len(g.opts.GatedMetrics) != 1 {
		t.Fatalf("--metrics p50 --rounds 6: %+v %v", g, err)
	}
	if _, err := parseGateArgs([]string{"--baseline-target", u, "--metrics", "all", "--rounds", "7", u}); err == nil || !strings.Contains(err.Error(), "use --rounds 9 or more") {
		t.Fatalf("--metrics all --rounds 7: %v", err)
	}
	if _, err := parseGateArgs([]string{"--baseline", base, "--metrics", "p90", u}); err == nil || !strings.Contains(err.Error(), `unknown metric "p90"`) {
		t.Fatalf("--metrics p90: %v", err)
	}
	g, err = parseGateArgs([]string{"--baseline", base, u})
	if err != nil || g.opts.MaxRegression != gate.DefaultSequentialMaxRegression {
		t.Fatalf("sequential default: %v %v", g.opts.MaxRegression, err)
	}
	g, _ = parseGateArgs([]string{"--baseline", base, "--max-regression", "5%", "--fail-on-noise", u})
	if g.opts.MaxRegression != 0.05 || !g.failOnNoise {
		t.Fatalf("explicit: %+v", g.opts)
	}
}

func TestGateSequentialWarnsAboutDrift(t *testing.T) {
	dir := t.TempDir()
	base := writeGateFile(t, dir, "base.json", 10, 6)
	cur := writeGateFile(t, dir, "cur.json", 12, 6) // +20%: under the sequential 25% default
	a, out, errb := gateApp()
	if code := a.Main([]string{"gate", "--baseline", base, "--current", cur}); code != ExitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	if !strings.Contains(out.String(), "different times") || !strings.Contains(out.String(), "sequential") {
		t.Fatalf("no drift warning:\n%s", out)
	}
}

// TestGateInterleavedRealRuns runs two local servers side by side: the same
// route passes, a 4x slower current build fails.
func TestGateInterleavedRealRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("real runs")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(20 * time.Millisecond)
		} else {
			time.Sleep(5 * time.Millisecond)
		}
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	dir := t.TempDir()
	js := filepath.Join(dir, "g.json")
	run := func(args ...string) (int, string) {
		a, out, errb := gateApp()
		code := a.Main(append([]string{"gate"}, args...))
		return code, out.String() + errb.String()
	}
	// A busy test machine can make the same route "too noisy to judge"
	// (exit 0 without --fail-on-noise); it must never be a regression.
	// Per-round values of 1 s rounds scatter by 20% or more on a loaded
	// Windows box. The test gates on p50 only (7 rounds by default) with a
	// 50% threshold: the 4x slower route clears it by far, and a same-route
	// false alarm needs a 1.5x shift in all seven rounds.
	flags := []string{"-c", "2", "-d", "1s", "--allow-private", "--quiet", "--max-regression", "50%", "--metrics", "p50"}
	if code, s := run(append([]string{"--baseline-target", srv.URL + "/fast", srv.URL + "/fast", "--json", js}, flags...)...); code != ExitOK {
		t.Fatalf("same: %d %s", code, s)
	}
	var rep gate.Report
	jb, _ := os.ReadFile(js)
	if err := json.Unmarshal(jb, &rep); err != nil || rep.Mode != gate.ModeInterleaved || rep.BaselineRuns != 7 || rep.Regressed {
		t.Fatalf("json: %v %s", err, jb)
	}
	// The slower route must fail the gate. The one other honest answer is
	// "too noisy to judge": a machine starved for seconds (seen: p50
	// scattering 51% across rounds under a CPU burner) makes the rounds say
	// nothing; it must never pass as "no regression".
	code, s := run(append([]string{"--baseline-target", srv.URL + "/fast", "--current-target", srv.URL + "/slow"}, flags...)...)
	switch {
	case code == ExitAssertions && strings.Contains(s, "interleaved"):
	case code == ExitOK && strings.Contains(s, "TOO NOISY TO JUDGE"):
		t.Logf("busy machine: the slow route was too noisy to judge\n%s", s)
	default:
		t.Fatalf("slow: %d %s", code, s)
	}
}
