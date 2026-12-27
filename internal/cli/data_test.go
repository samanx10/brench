package cli

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// userTarget records the "u" query value of every request.
func userTarget(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Query().Get("u"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok": true}`)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := append([]string(nil), seen...)
		sort.Strings(out)
		return out
	}
}

func TestRunDataFlagChecksAndOutputs(t *testing.T) {
	srv, seen := userTarget(t)
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "people.csv")
	if err := os.WriteFile(csvPath, []byte("user,secret\nalice,s3cr3t-a\nbob,s3cr3t-b\ncarol,s3cr3t-c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonPath, junitPath, mdPath := filepath.Join(dir, "r.json"), filepath.Join(dir, "r.xml"), filepath.Join(dir, "r.md")
	app, out, errb, _ := testApp(t)
	code := app.Main([]string{"run", srv.URL + "/?u={{.Data.user}}&p={{.Data.secret}}", "--allow-private", "-c", "2", "-d", "10s",
		"--data", csvPath, "--data-mode", "unique", "--check", "status=200", "--check", "json=ok=true", "--check", "contains=nope",
		"--json", jsonPath, "--junit", junitPath, "--md", mdPath, "--no-color"})
	if code != ExitAssertions { // contains=nope fails on every response
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if got := strings.Join(seen(), ","); got != "alice,bob,carol" {
		t.Fatalf("rows sent: %s", got)
	}
	report := out.String()
	for _, want := range []string{"Checks", "status is 200", `json ok is "true"`, `body contains "nope"`, "Test data", "people.csv: 3 rows, unique", "all 3 rows of people.csv were used once each"} {
		if !strings.Contains(report, want) {
			t.Errorf("terminal report lacks %q:\n%s", want, report)
		}
	}
	raw, _ := os.ReadFile(jsonPath)
	for _, secret := range []string{"alice", "s3cr3t", strings.ReplaceAll(dir, `\`, `\\`)} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("JSON report holds %q", secret)
		}
	}
	var res models.FinalResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if res.Test.Config.Data == nil || res.Test.Config.Data.File != "people.csv" || len(res.Checks) != 3 || res.Checks[2].Fails != 3 || res.Checks[0].Passes != 3 {
		t.Fatalf("config data %+v checks %+v", res.Test.Config.Data, res.Checks)
	}
	var suite junitSuite
	xb, _ := os.ReadFile(junitPath)
	if err := xml.Unmarshal(xb, &suite); err != nil {
		t.Fatal(err)
	}
	if suite.Tests != 4 || suite.Failures != 1 || len(suite.TestCases) != 4 || suite.TestCases[3].Failure == nil {
		t.Fatalf("junit: tests %d failures %d %+v", suite.Tests, suite.Failures, suite.TestCases)
	}
	md, _ := os.ReadFile(mdPath)
	if !strings.Contains(string(md), "Checks (3, 3 failed)") || !strings.Contains(string(md), "Test data: `people.csv`, 3 rows, unique.") {
		t.Fatalf("markdown:\n%s", md)
	}
}

func TestRunConfigDataPathIsRelativeToTheConfig(t *testing.T) {
	srv, seen := userTarget(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "cfg")
	if err := os.MkdirAll(filepath.Join(sub, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "data", "ids.txt"), []byte("7\n8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("name: rel\nurl: %s/?u={{.Data.line}}\nworkers: 1\ndurationSeconds: 10\ndata:\n  file: data/ids.txt\n  onEnd: stop\ncheck:\n  - status: 2xx\n", srv.URL)
	cfgPath := filepath.Join(sub, "bench.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	app, out, errb, _ := testApp(t)
	if code := app.Main([]string{"run", "-f", cfgPath, "--allow-private", "-q"}); code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if got := strings.Join(seen(), ","); got != "7,8" {
		t.Fatalf("rows: %s", got)
	}
}

func TestRunDataUsageErrors(t *testing.T) {
	srv := target(t)
	for _, args := range [][]string{
		{"--data-mode", "random"},
		{"--data", filepath.Join(t.TempDir(), "missing.csv")},
		{"--check", "speed=fast"},
		{"--check", "status=abc"},
		{"--data", "x.csv", "--data-mode", "shuffle"},
	} {
		app, _, errb, _ := testApp(t)
		code := app.Main(append([]string{"run", srv.URL, "--allow-private", "-d", "1s"}, args...))
		if code != ExitUsage {
			t.Errorf("%v: exit %d, want %d (%s)", args, code, ExitUsage, errb)
		}
	}
}

func TestDistRunSendsRowsNotTheFile(t *testing.T) {
	srv, seen := userTarget(t)
	a1, fp1 := tlsTestAgent(t, "127.0.0.1:0")
	a2, fp2 := tlsTestAgent(t, "127.0.0.1:0")
	dir := t.TempDir()
	var b bytes.Buffer
	b.WriteString("user\n")
	for i := range 9 {
		fmt.Fprintf(&b, "user%d\n", i)
	}
	csvPath := filepath.Join(dir, "u.csv")
	if err := os.WriteFile(csvPath, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonPath := filepath.Join(dir, "d.json")
	app, out, errb, _ := testApp(t)
	code := app.Main([]string{"run", srv.URL + "/?u={{.Data.user}}", "--allow-private", "-c", "2", "-d", "10s",
		"--data", csvPath, "--data-mode", "unique", "--check", "status=200",
		"--agents", a1 + "#" + fp1 + "," + a2 + "#" + fp2, "--agent-token", "t", "--json", jsonPath, "-q"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	got := seen()
	if len(got) != 9 {
		t.Fatalf("%d requests: %v", len(got), got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] == got[i-1] {
			t.Fatalf("row %s used twice", got[i])
		}
	}
	raw, _ := os.ReadFile(jsonPath)
	if strings.Contains(string(raw), "user3") {
		t.Fatal("rows in the distributed report")
	}
	var res models.FinalResult
	_ = json.Unmarshal(raw, &res)
	if len(res.Data) != 1 || res.Data[0].Rows != 9 || res.Data[0].Source != "u.csv" || len(res.Checks) != 1 || res.Checks[0].Passes != 9 {
		t.Fatalf("data %+v checks %+v", res.Data, res.Checks)
	}
}
