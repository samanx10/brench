package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDryRunSendsNothing(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	p := filepath.Join(dir, "bench.yaml")
	text := "baseUrl: " + srv.URL + "\nvars: {tenant: acme}\nheaders:\n  Authorization: Bearer ${env:TOKEN}\n  X-Key: ${env:TOKEN}\nduration: 1m\nrequestsPerSecond: 20\nslo: p99<200ms\n" +
		"environments:\n  ci: {duration: 5s}\nscenario:\n  mode: sequence\n  steps:\n    - name: login\n      method: POST\n      url: /login\n      body: '{\"t\":\"${env:TOKEN}\"}'\n      extract: {sid: data.sid}\n    - url: /t/{{.Vars.tenant}}/{{.Vars.sid}}\n      check: [{status: 2xx}]\n"
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	a, out, errb, _ := testApp(t)
	a.getenv = func(k string) string { return map[string]string{"TOKEN": "s3cr3t-value"}[k] }
	if code := a.Main([]string{"run", "-f", p, "-e", "ci", "--allow-private", "--dry-run", "--md", filepath.Join(dir, "x.md")}); code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if hits.Load() != 0 {
		t.Fatalf("--dry-run sent %d requests", hits.Load())
	}
	s := out.String()
	for _, want := range []string{
		"brench dry run: the plan, nothing sent", "environment  ci   (has: ci)", "vars         tenant=acme",
		"constant rate, 20 iterations/s for 5s", "step 1       login: POST " + srv.URL + "/login",
		"step 2       GET " + srv.URL + "/t/acme/{{.Vars.sid}}", "Authorization: [redacted]", "X-Key: [redacted]",
		`body {"t":"${env:TOKEN}"}`, "extract sid <- data.sid", "slo          p99<200ms", "outputs      md -> ", "loopback and private targets allowed",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("plan lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "s3cr3t-value") {
		t.Fatalf("a secret was printed:\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.md")); err == nil {
		t.Fatal("--dry-run wrote an output")
	}

	a, out, _, _ = testApp(t)
	a.getenv = func(k string) string { return map[string]string{"TOKEN": "s3cr3t-value"}[k] }
	if code := a.Main([]string{"run", "-f", p, "--allow-private", "--dry-run", "-o", "json"}); code != ExitOK {
		t.Fatalf("json exit %d", code)
	}
	var plan runPlan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !plan.DryRun || plan.Executor != "constant-rate" || plan.Resolved.DurationSeconds != 60 || len(plan.Requests) != 2 || plan.SLO != "p99<200ms" {
		t.Fatalf("plan %+v", plan)
	}
	if strings.Contains(out.String(), "s3cr3t-value") || strings.Contains(out.String(), `\u003c`) {
		t.Fatalf("json plan: %s", out)
	}
	if hits.Load() != 0 {
		t.Fatal("--dry-run -o json sent requests")
	}
}

func TestDryRunStillChecksTheConfig(t *testing.T) {
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "http://127.0.0.1:1/", "--dry-run"}); code != ExitUsage {
		t.Fatalf("a blocked target passed --dry-run: %d", code)
	}
	if !strings.Contains(errb.String(), "--allow-private") {
		t.Fatalf("stderr: %s", errb)
	}
}

func TestHider(t *testing.T) {
	h := newHider(map[string]string{"A": "abcdef", "B": "abc", "C": "x"})
	if got := h.hide("abcdef abc x"); got != "${env:A} ${env:B} x" {
		t.Fatalf("hide = %q", got)
	}
	if got := h.bodyPreview(strings.Repeat("é", 100), 11); !strings.HasPrefix(got, "ééééé…") {
		t.Fatalf("preview = %q", got)
	}
}

func TestDryRunOneWorker(t *testing.T) {
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "https://a.example/", "-c", "1", "-d", "2s", "--dry-run"}); code != ExitOK {
		t.Fatalf("exit %d %s", code, errb)
	}
	if !strings.Contains(out.String(), "closed loop, 1 worker for 2s") {
		t.Fatalf("plan:\n%s", out)
	}
}
