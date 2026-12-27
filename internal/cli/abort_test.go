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

func failingTarget(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAbortFlags(t *testing.T) {
	cases := []struct {
		args    []string
		on      bool
		after   int
		wantErr string
	}{
		{[]string{"--slo", "p99<1s", "--abort-on-fail"}, true, 0, ""},
		{[]string{"--slo", "p99<1s", "--abort-after", "30s"}, true, 30, ""}, // implies --abort-on-fail
		{[]string{"--slo", "p99<1s", "--abort-after", "0"}, true, 1, ""},
		{[]string{"--slo", "p99<1s", "--abort-on-fail=false", "--abort-after", "5s"}, false, 5, ""},
		{[]string{"--abort-on-fail"}, false, 0, "give the checks with --slo"},
		{[]string{"--slo", "p99<1s", "--abort-after", "soon"}, false, 0, "--abort-after"},
	}
	for _, c := range cases {
		o, err := parseRunArgs(append([]string{"http://127.0.0.1:1/"}, c.args...))
		var cfg models.TestConfig
		if err == nil {
			cfg, _, _, err = o.testConfig(func(string) string { return "" })
		}
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%v: err %v, want %q", c.args, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%v: %v", c.args, err)
			continue
		}
		if cfg.AbortOnFail != c.on || cfg.AbortAfterSeconds != c.after {
			t.Errorf("%v: abortOnFail %v after %d, want %v %d", c.args, cfg.AbortOnFail, cfg.AbortAfterSeconds, c.on, c.after)
		}
	}
}

func TestRunAbortOnFail(t *testing.T) {
	srv := failingTarget(t)
	dir := t.TempDir()
	js, md := filepath.Join(dir, "r.json"), filepath.Join(dir, "r.md")
	a, out, errb, _ := testApp(t)
	start := time.Now()
	code := a.Main([]string{"run", srv.URL, "--allow-private", "--rate", "300", "-d", "30s",
		"--slo", "error-rate<1%,p99<5s", "--abort-on-fail", "--abort-after", "1s", "--json", js, "--md", md})
	if code != ExitAssertions {
		t.Fatalf("exit %d, want %d\n%s\n%s", code, ExitAssertions, out, errb)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("took %v: the run should have stopped soon after 1s", took)
	}
	o := out.String()
	for _, want := range []string{"stopped early by --abort-on-fail", "Stopped early at 0:0", "error-rate<1% missed (100%"} {
		if !strings.Contains(o, want) {
			t.Errorf("report missing %q\n%s", want, o)
		}
	}
	var fr models.FinalResult
	b, _ := os.ReadFile(js)
	if err := json.Unmarshal(b, &fr); err != nil || fr.Aborted == nil || fr.Aborted.Check != "error-rate<1%" || !fr.Test.Config.AbortOnFail {
		t.Fatalf("json aborted = %+v (err %v)", fr.Aborted, err)
	}
	m, _ := os.ReadFile(md)
	if !strings.Contains(string(m), "stopped early") || !strings.Contains(string(m), "[!CAUTION]") {
		t.Errorf("markdown:\n%s", m)
	}
	// --quiet says it in the one line.
	a, out, _, _ = testApp(t)
	if code := a.Main([]string{"run", srv.URL, "--allow-private", "--rate", "300", "-d", "30s", "-q",
		"--slo", "error-rate<1%", "--abort-after", "1s"}); code != ExitAssertions || !strings.Contains(out.String(), "by --abort-on-fail") {
		t.Fatalf("quiet: exit %d %q", code, out)
	}
}

func TestDistRunAbortOnFail(t *testing.T) {
	srv := failingTarget(t)
	a1, fp1 := tlsTestAgent(t, "127.0.0.1:0")
	a2, fp2 := tlsTestAgent(t, "127.0.0.1:0")
	js := filepath.Join(t.TempDir(), "d.json")
	app, out, errb, _ := testApp(t)
	start := time.Now()
	code := app.Main([]string{"run", srv.URL, "--allow-private", "--rate", "200", "-d", "30s",
		"--agents", a1 + "#" + fp1 + "," + a2 + "#" + fp2, "--agent-token", "t",
		"--slo", "error-rate<1%", "--abort-on-fail", "--abort-after", "1s", "--json", js})
	if code != ExitAssertions {
		t.Fatalf("exit %d, want %d\n%s\n%s", code, ExitAssertions, out, errb)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("took %v", took)
	}
	var fr models.FinalResult
	b, _ := os.ReadFile(js)
	if err := json.Unmarshal(b, &fr); err != nil || fr.Aborted == nil || fr.Aborted.Requests < 100 {
		t.Fatalf("aborted = %+v (err %v)\n%s", fr.Aborted, err, errb)
	}
	if strings.Contains(out.String(), "Ctrl-C") {
		t.Errorf("an abort is not an interrupt:\n%s", out)
	}
}

// The live dashboard closes cleanly when the engine stops itself.
func TestRunAbortOnFailLiveView(t *testing.T) {
	srv := failingTarget(t)
	app, out, errb, _ := ttyApp(t, true, true, map[string]string{"COLUMNS": "100"})
	code := app.Main([]string{"run", srv.URL, "--allow-private", "--rate", "200", "-d", "30s",
		"--slo", "error-rate<1%", "--abort-after", "1s"})
	if code != ExitAssertions {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if !strings.Contains(out.String(), "stopped early by --abort-on-fail") || !strings.Contains(errb.String(), "\x1b[?25h") {
		t.Fatalf("report or cursor restore missing\n%s", out)
	}
}
