package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/models"
)

func TestRunBenchmarkEnvAllowlist(t *testing.T) {
	getenv := func(k string) string { return map[string]string{"TOKEN": "t", "SECRET": "leak-me"}[k] }
	c := startInProcess(t, Options{Limits: models.DefaultLimits(), EnvLookup: envexpand.Allowlist([]string{"TOKEN", "UNSET"}, getenv, "brench mcp --env-allow")})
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
		ReportDir: dir, EnvLookup: envexpand.Allowlist([]string{"TOKEN"}, getenv, "brench mcp --env-allow")})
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
