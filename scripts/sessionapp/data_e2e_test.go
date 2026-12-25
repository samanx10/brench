package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestCSVUsersLogIn runs examples/data-login.yaml against the app with the
// example's CSV of users in unique mode: every user signs in exactly once,
// every check of every step passes, the run ends when the rows are used up,
// and the saved report holds no user name or password.
func TestCSVUsersLogIn(t *testing.T) {
	if testing.Short() {
		t.Skip("runs load")
	}
	app := NewApp("demo-pass")
	srv := httptest.NewServer(app)
	defer srv.Close()
	src := filepath.Join("..", "..", "examples", "data-login.yaml")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// The config, pointed at this app, next to a copy of the users file.
	cfgPath := filepath.Join(dir, "data-login.yaml")
	if err := os.WriteFile(cfgPath, []byte(strings.ReplaceAll(string(raw), "http://127.0.0.1:18520", srv.URL)), 0o600); err != nil {
		t.Fatal(err)
	}
	users, err := os.ReadFile(filepath.Join("..", "..", "examples", "data", "users.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "users.csv"), users, 0o600); err != nil {
		t.Fatal(err)
	}
	jsonPath := filepath.Join(dir, "out.json")
	code, out, errb := brench(t, "run", "-f", cfgPath, "-c", "3", "-d", "20s", "--data-mode", "unique", "--allow-private", "--no-live", "-q",
		"--json", jsonPath, "--slo", "checks>=100%")
	if code != 0 {
		t.Fatalf("run: exit %d\n%s\n%s", code, out, errb)
	}
	names := strings.Fields("ada grace linus margaret ken barbara dennis frances")
	logins := app.Logins()
	if len(logins) != len(names) {
		t.Fatalf("logins %v", logins)
	}
	for _, n := range names {
		if logins[n] != 1 {
			t.Fatalf("%s signed in %d times (logins %v)", n, logins[n], logins)
		}
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var res models.FinalResult
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	if res.Test.Status != models.StatusCompleted || res.Metrics.FailedRequests != 0 || res.Metrics.TotalRequests != int64(5*len(names)) {
		t.Fatalf("status %s, %d requests, %d failed", res.Test.Status, res.Metrics.TotalRequests, res.Metrics.FailedRequests)
	}
	if len(res.Checks) == 0 {
		t.Fatal("no checks in the report")
	}
	for _, c := range res.Checks {
		if c.Fails != 0 || c.Passes == 0 {
			t.Errorf("check %s / %s: %d passed, %d failed", c.Step, c.Name, c.Passes, c.Fails)
		}
	}
	if len(res.Data) != 1 || res.Data[0].Rows != len(names) || !res.Data[0].Exhausted || res.Data[0].Source != "users.csv" {
		t.Fatalf("data %+v", res.Data)
	}
	if res.SLO == nil || !res.SLO.Pass {
		t.Fatalf("slo %+v", res.SLO)
	}
	for _, secret := range append(names, "demo-pass", strings.ReplaceAll(dir, `\`, `\\`), filepath.ToSlash(dir)) {
		if strings.Contains(string(data), `"`+secret+`"`) || len(secret) > 12 && strings.Contains(string(data), secret) {
			t.Fatalf("the report holds %q", secret)
		}
	}
}
