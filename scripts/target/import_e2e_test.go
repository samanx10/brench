package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/cli"
	"github.com/samanx10/brench/internal/models"
)

// brench runs the brench command line in-process.
func brench(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cli.New(cli.BuildInfo{Version: "test"}, &out, &errb).Main(args)
	return code, out.String(), errb.String()
}

// TestImportedConfigsRunAgainstTarget is the end-to-end check for the
// importers: a HAR recorded against this target and an OpenAPI spec that
// describes it become configs, and brench runs them with every step answered.
func TestImportedConfigsRunAgainstTarget(t *testing.T) {
	if testing.Short() {
		t.Skip("runs load for a few seconds")
	}
	srv := httptest.NewServer(newHandler(time.Now()))
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("BRENCH_E2E_TOKEN", "e2e-secret") // the HAR's Authorization value

	// A browser session against the target: the page, its CSS (dropped as
	// static), two API calls and a request repeated (deduplicated).
	entry := func(ms int, method, path, rtype, extra string) string {
		ts := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC).Add(time.Duration(ms) * time.Millisecond).Format(time.RFC3339Nano)
		return fmt.Sprintf(`{"startedDateTime": %q, "time": 5, "_resourceType": %q,
		  "request": {"method": %q, "url": %q, "headers": [{"name": "accept", "value": "*/*"}%s]},
		  "response": {"status": 200, "content": {"mimeType": "text/plain"}}}`, ts, rtype, method, srv.URL+path, extra)
	}
	auth := `, {"name": "Authorization", "value": "Bearer e2e-secret"}`
	har := `{"log": {"entries": [` + strings.Join([]string{
		entry(0, "GET", "/", "document", ""),
		entry(10, "GET", "/static/site.css", "stylesheet", ""),
		entry(50, "GET", "/json", "fetch", auth),
		entry(80, "GET", "/sleep?ms=1", "fetch", auth),
		entry(120, "GET", "/json", "fetch", auth),
	}, ",") + `]}}`
	harPath := filepath.Join(dir, "session.har")
	if err := os.WriteFile(harPath, []byte(har), 0o600); err != nil {
		t.Fatal(err)
	}
	harCfg := filepath.Join(dir, "session.yaml")
	if code, _, errb := brench(t, "import", "har", harPath, "-o", harCfg); code != 0 {
		t.Fatalf("import har: exit %d: %s", code, errb)
	}
	cfgText, _ := os.ReadFile(harCfg)
	if strings.Contains(string(cfgText), "e2e-secret") || !strings.Contains(string(cfgText), "${env:TOKEN}") {
		t.Fatalf("secret not replaced:\n%s", cfgText)
	}
	t.Setenv("TOKEN", "e2e-secret")
	checkRun(t, harCfg, dir, "har", 3)

	spec := `openapi: 3.1.0
info: {title: target, version: "1"}
servers: [{url: "` + srv.URL + `"}]
paths:
  /: {get: {operationId: hello}}
  /json: {get: {operationId: json}}
  /sleep:
    get:
      operationId: sleep
      parameters: [{name: ms, in: query, required: true, schema: {type: integer, default: 2}}]
  /status:
    get:
      operationId: status
      parameters: [{name: code, in: query, required: true, example: 204}]
  /big:
    post:
      operationId: notImported
`
	specPath := filepath.Join(dir, "target.yaml")
	if err := os.WriteFile(specPath, []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	apiCfg := filepath.Join(dir, "api.yaml")
	if code, _, errb := brench(t, "import", "openapi", specPath, "-o", apiCfg); code != 0 {
		t.Fatalf("import openapi: exit %d: %s", code, errb)
	}
	checkRun(t, apiCfg, dir, "openapi", 4)

	// brench curl against the same target.
	code, out, errb := brench(t, "curl", "-c", "2", "-d", "1s", "--allow-private", "-q", "--",
		"curl "+srv.URL+"/json -H 'Authorization: Bearer e2e-secret' --compressed")
	if code != 0 || strings.Contains(out+errb, "e2e-secret") {
		t.Fatalf("curl: exit %d\n%s\n%s", code, out, errb)
	}
}

func checkRun(t *testing.T, cfgPath, dir, name string, wantSteps int) {
	t.Helper()
	jsonPath := filepath.Join(dir, name+".json")
	code, out, errb := brench(t, "run", "-f", cfgPath, "-c", "2", "-d", "1s", "--allow-private", "--no-live", "-q", "--json", jsonPath)
	if code != 0 {
		t.Fatalf("%s run: exit %d\n%s\n%s", name, code, out, errb)
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("e2e-secret")) {
		t.Fatalf("%s: secret in the report", name)
	}
	var res models.FinalResult
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	steps := res.Steps
	if len(steps) != wantSteps {
		t.Fatalf("%s: %d steps in the report, want %d", name, len(steps), wantSteps)
	}
	for _, st := range steps {
		if st.Requests == 0 || st.Failed != 0 {
			t.Fatalf("%s: step %s: %d requests, %d failed", name, st.Name, st.Requests, st.Failed)
		}
	}
}
