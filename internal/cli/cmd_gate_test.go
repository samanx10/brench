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
	a.Main([]string{"gate", "--baseline", base, "--current", slow, "--md", "-"})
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
	base := filepath.Join(dir, "base.json")
	run := func(args ...string) (int, string) {
		a, out, errb := gateApp()
		code := a.Main(append([]string{"gate"}, args...))
		return code, out.String() + errb.String()
	}
	flags := []string{"-c", "4", "-d", "1s", "--allow-private", "--runs", "4", "--quiet"}
	if code, s := run(append([]string{"--save-baseline", base, srv.URL + "/fast"}, flags...)...); code != ExitOK {
		t.Fatalf("save: %d %s", code, s)
	}
	if code, s := run(append([]string{"--baseline", base, srv.URL + "/fast"}, flags...)...); code != ExitOK {
		t.Fatalf("same route: %d %s", code, s)
	}
	if code, s := run(append([]string{"--baseline", base, srv.URL + "/slow"}, flags...)...); code != ExitAssertions {
		t.Fatalf("slow route: %d %s", code, s)
	}
}
