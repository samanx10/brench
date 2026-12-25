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
// cookies, a created id behind an absolute Location, a cookie set on a 303
// the client follows) is imported and replayed by brench with no hand edits,
// and every step of every iteration succeeds. The same recording imported
// with --no-correlate fails, which shows the app really checks.
func TestRecordedSessionReplays(t *testing.T) {
	if testing.Short() {
		t.Skip("runs load for a few seconds")
	}
	const password = "e2e-pass-1"
	app := NewApp(password)
	srv := httptest.NewServer(app)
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
	// The 303 and the GET /home the recorder made to follow it are one step.
	for _, want := range []string{"correlated csrf_token", "correlated access_token", "correlated user_id", "correlated location", "correlated cookie sid",
		"folded 1 recorded redirect", "GET /welcome -> GET /home"} {
		if !strings.Contains(errb, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errb)
		}
	}
	text, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(text), password) || !strings.Contains(string(text), "# Correlated automatically") ||
		!strings.Contains(string(text), "/{{relpath .Vars.location}}") {
		t.Fatalf("config:\n%s", text)
	}
	t.Setenv("PASSWORD", password)
	// Both HTTP clients: the direct HTTP/1.1 path sends the GETs (redirect
	// hops included), net/http the POSTs; nethttp sends everything.
	for _, client := range []string{"", "nethttp"} {
		t.Setenv("BRENCH_HTTP_CLIENT", client)
		before := app.HomeHits.Load()
		steps := runSteps(t, cfgPath, filepath.Join(dir, "on"+client+".json"))
		checkReplay(t, steps, 7)
		checkHomeOnce(t, steps, app.HomeHits.Load()-before)
	}

	// --keep-redirects: two steps again, and the follow-up is sent twice
	// per iteration (once by the client following the 303, once as a step).
	keptPath := filepath.Join(dir, "kept.yaml")
	if code, _, errb := brench(t, "import", "har", harPath, "--keep-redirects", "-o", keptPath); code != 0 ||
		strings.Contains(errb, "folded") || !strings.Contains(errb, "correlated cookie seen") {
		t.Fatalf("import --keep-redirects: exit %d: %s", code, errb)
	}
	for _, client := range []string{"", "nethttp"} {
		t.Setenv("BRENCH_HTTP_CLIENT", client)
		before := app.HomeHits.Load()
		steps := runSteps(t, keptPath, filepath.Join(dir, "kept"+client+".json"))
		checkReplay(t, steps, 8)
		if hits, n := app.HomeHits.Load()-before, steps[len(steps)-1].Requests; hits < 2*n {
			t.Fatalf("%s: /home hit %d times for %d iterations, want twice each", client, hits, n)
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

// TestRecordedSessionReplaysWeighted: the same recording imported with
// --weighted chains values too. Steps are picked at random, so a step can run
// before the one that produces its value; but every step, the item fetch
// included, succeeds once its producers have run on that virtual user, which
// the uncorrelated import never does for the item.
func TestRecordedSessionReplaysWeighted(t *testing.T) {
	if testing.Short() {
		t.Skip("runs load for a few seconds")
	}
	const password = "e2e-pass-2"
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
	ok2xx := func(cfgPath, jsonPath string) map[string]int64 {
		out := map[string]int64{}
		for _, st := range runSteps(t, cfgPath, jsonPath) {
			for c, n := range st.StatusCodes {
				if c >= 200 && c <= 299 {
					out[st.Name] += n
				}
			}
			if st.Requests == 0 {
				t.Fatalf("step %s never ran", st.Name)
			}
		}
		return out
	}
	cfgPath := filepath.Join(dir, "weighted.yaml")
	if code, _, errb := brench(t, "import", "har", harPath, "--weighted", "-o", cfgPath); code != 0 || !strings.Contains(errb, "correlated location") {
		t.Fatalf("import --weighted: exit %d: %s", code, errb)
	}
	t.Setenv("PASSWORD", password)
	for _, client := range []string{"", "nethttp"} {
		t.Setenv("BRENCH_HTTP_CLIENT", client)
		jsonPath := filepath.Join(dir, "on"+client+".json")
		on := ok2xx(cfgPath, jsonPath)
		if len(on) != 7 {
			t.Fatalf("%s: every step should succeed at least once with correlation: %v", client, on)
		}
		checkWeightedWaits(t, client, jsonPath)
	}
	t.Setenv("BRENCH_HTTP_CLIENT", "")
	rawPath := filepath.Join(dir, "raw.yaml")
	if code, _, errb := brench(t, "import", "har", harPath, "--weighted", "--no-correlate", "--show-secrets", "-o", rawPath); code != 0 {
		t.Fatalf("import --no-correlate: exit %d: %s", code, errb)
	}
	off := ok2xx(rawPath, filepath.Join(dir, "off.json"))
	for name := range off {
		if strings.HasPrefix(name, "GET /api/items/itm_") {
			t.Fatalf("without correlation the deleted item is never found: %v", off)
		}
	}
	if len(off) == 0 || len(off) == 7 {
		t.Fatalf("without correlation some steps succeed (the recorded token is still valid), not all: %v", off)
	}
}

// checkHomeOnce: the folded /welcome step reaches /home once per request.
// A worker can be cut off at the end of the run after its request reached
// the app but before it was counted, so a few extra hits are allowed.
func checkHomeOnce(t *testing.T, steps []models.StepStats, hits int64) {
	t.Helper()
	last := steps[len(steps)-1]
	if last.Name != "GET /welcome -> /home" {
		t.Fatalf("last step %q", last.Name)
	}
	if hits < last.Requests || hits > last.Requests+8 {
		t.Fatalf("/home hit %d times for %d requests of %s: the follow-up should run once", hits, last.Requests, last.Name)
	}
}

// checkReplay: every step of every iteration of a correlated replay succeeds.
func checkReplay(t *testing.T, steps []models.StepStats, want int) {
	t.Helper()
	if len(steps) != want {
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
}

// checkWeightedWaits: a step that sends the bearer token is never picked
// before the login that produced it (no 401), the owner listing (token and
// user id from the same login, nothing used up) never fails, and the picks
// that waited are counted as skipped, not failed.
func checkWeightedWaits(t *testing.T, client, jsonPath string) {
	t.Helper()
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var res models.FinalResult
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	var skipped int64
	for _, st := range res.Steps {
		skipped += st.Skipped
		bearer := strings.HasPrefix(st.Name, "POST /api/items") || strings.Contains(st.Name, "/api/items/") || strings.Contains(st.Name, "{location}")
		if strings.HasPrefix(st.Name, "GET /api/items") && !strings.Contains(st.Name, "{") && st.Failed != 0 {
			t.Errorf("%s: %s failed %d times: %v", client, st.Name, st.Failed, st.StatusCodes)
		}
		if bearer && st.StatusCodes[401] != 0 {
			t.Errorf("%s: %s sent before its token was set: %v", client, st.Name, st.StatusCodes)
		}
		if strings.HasPrefix(st.Name, "GET /login") && st.Skipped != 0 {
			t.Errorf("%s: GET /login needs nothing but was skipped %d times", client, st.Skipped)
		}
	}
	if skipped == 0 {
		t.Errorf("%s: no pick waited for a value; the first picks of each user should", client)
	}
}
