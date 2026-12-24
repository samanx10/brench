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
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"vs", fast.URL, slow.URL, "--allow-private", "-c", "2", "--rounds", "3", "--round", "1s",
		"--label-a", "fast", "--label-b", "slow", "-H", "Authorization: Bearer secret", "--json", jsonPath, "--md", mdPath, "--share-dir", filepath.Join(dir, "share")})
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
}
