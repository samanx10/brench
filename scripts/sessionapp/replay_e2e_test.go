package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/cli"
	"github.com/samanx10/brench/internal/models"
)

func brench(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cli.New(cli.BuildInfo{Version: "test"}, &out, &errb).Main(args)
	return code, out.String(), errb.String()
}

// runSteps runs cfgPath against the app and returns the per-step stats.
func runSteps(t *testing.T, cfgPath, jsonPath string) []models.StepStats {
	t.Helper()
	code, out, errb := brench(t, "run", "-f", cfgPath, "-c", "4", "-d", "2s", "--allow-private", "--no-live", "-q", "--json", jsonPath)
	if code != 0 && code != 1 {
		t.Fatalf("run: exit %d\n%s\n%s", code, out, errb)
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var res models.FinalResult
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	return res.Steps
}

// TestRecordedSessionReplays is the end-to-end proof for HAR correlation: a
// session recorded against the app (CSRF hidden field, bearer token, session
// cookies, a created id) is imported and replayed by brench with no hand
// edits, and every step of every iteration succeeds. The same recording
// imported with --no-correlate fails, which shows the app really checks.
func TestRecordedSessionReplays(t *testing.T) {
	if testing.Short() {
		t.Skip("runs load for a few seconds")
	}
	const password = "e2e-pass-1"
	srv := httptest.NewServer(NewApp(password))
	defer srv.Close()
	har, err := Record(srv.URL, password)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	harPath := filepath.Join(dir, "session.har")
	if err := os.WriteFile(harPath, har, 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "session.yaml")
	code, _, errb := brench(t, "import", "har", harPath, "-o", cfgPath)
	if code != 0 {
		t.Fatalf("import: exit %d: %s", code, errb)
	}
	for _, want := range []string{"correlated csrf_token", "correlated access_token", "correlated user_id", "correlated location", "correlated cookie sid"} {
		if !strings.Contains(errb, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errb)
		}
	}
	text, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(text), password) || !strings.Contains(string(text), "# Correlated automatically") {
		t.Fatalf("config:\n%s", text)
	}
	t.Setenv("PASSWORD", password)
	steps := runSteps(t, cfgPath, filepath.Join(dir, "on.json"))
	if len(steps) != 6 {
		t.Fatalf("%d steps", len(steps))
	}
	for _, st := range steps {
		if st.Requests == 0 || st.Failed != 0 {
			t.Fatalf("step %s: %d requests, %d failed, codes %v", st.Name, st.Requests, st.Failed, st.StatusCodes)
		}
		for c := range st.StatusCodes {
			if c < 200 || c > 299 {
				t.Fatalf("step %s: status %d", st.Name, c)
			}
		}
		if st.Requests != steps[0].Requests {
			t.Fatalf("every iteration runs every step: %s %d vs %d", st.Name, st.Requests, steps[0].Requests)
		}
	}

	// Replayed as recorded, the second login reuses a spent CSRF token.
	rawPath := filepath.Join(dir, "raw.yaml")
	if code, _, errb := brench(t, "import", "har", harPath, "--no-correlate", "--show-secrets", "-o", rawPath); code != 0 {
		t.Fatalf("import --no-correlate: exit %d: %s", code, errb)
	}
	failed := int64(0)
	for _, st := range runSteps(t, rawPath, filepath.Join(dir, "off.json")) {
		failed += st.Failed
	}
	if failed == 0 {
		t.Fatal("without correlation the replay should fail; the app is not checking")
	}
}
