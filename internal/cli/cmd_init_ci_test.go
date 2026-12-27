package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// chdir runs the test in a fresh directory (init ci looks for brench.yaml there).
func chdirTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	return dir
}

func TestInitCI(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  []string
		setup string // a brench.yaml to write first
		file  string
		want  []string
		yaml  bool
	}{
		{"github url", []string{"github", ":8080/health"}, "", ".github/workflows/brench.yml",
			[]string{"uses: samanx10/brench@main", "args: run http://localhost:8080/health -c 10 -d 30s --warmup 5s", `allow-private: "true"`, `slo: "p99<500ms,error-rate<1%"`, "curl -sS -o /dev/null http://localhost:8080/health", "TODO"}, true},
		{"github config found", []string{"github", "--start", "make run &"}, "url: https://api.example.com/x\n", ".github/workflows/brench.yml",
			[]string{"config: brench.yaml", "make run &", "curl -sS -o /dev/null https://api.example.com/x"}, true},
		{"github gate", []string{"github", "--gate"}, "", ".github/workflows/brench.yml",
			[]string{"baseline-target: http://127.0.0.1:8080/health", "command: http://127.0.0.1:8081/health", "rounds: \"8\""}, true},
		{"gitlab", []string{"gitlab", "https://staging.example.com/api", "--slo", "p99<250ms"}, "", ".gitlab-ci.yml",
			[]string{"image: golang:1.27", "go install github.com/samanx10/brench@latest", "brench run https://staging.example.com/api -c 10 -d 30s --warmup 5s --slo 'p99<250ms' --junit results/brench.xml", "junit: results/brench.xml", "distroless"}, true},
		{"circleci", []string{"circleci", "-f", "brench.yaml"}, "url: http://127.0.0.1:9000/\n", ".circleci/config.yml",
			[]string{"cimg/go:1.27", "background: true", "run -f brench.yaml --slo 'p99<500ms,error-rate<1%' --allow-private", "store_test_results"}, true},
		{"jenkins", []string{"jenkins"}, "", "Jenkinsfile",
			[]string{"pipeline {", "junit allowEmptyResults: true, testResults: 'results/brench.xml'", "--allow-private"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			if tc.setup != "" {
				if err := os.WriteFile("brench.yaml", []byte(tc.setup), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			a, out, errb, _ := testApp(t)
			if code := a.Main(append([]string{"init", "ci"}, tc.args...)); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, errb)
			}
			if !strings.Contains(out.String(), "Wrote "+tc.file) {
				t.Fatalf("stdout %s", out)
			}
			b, err := os.ReadFile(filepath.FromSlash(tc.file))
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.want {
				if !strings.Contains(string(b), w) {
					t.Errorf("missing %q in\n%s", w, b)
				}
			}
			if tc.yaml {
				var v map[string]any
				if err := yaml.Unmarshal(b, &v); err != nil {
					t.Fatalf("not YAML: %v\n%s", err, b)
				}
			}
			// Never overwritten without --force.
			a, _, errb, _ = testApp(t)
			if code := a.Main(append([]string{"init", "ci"}, tc.args...)); code != ExitUsage || !strings.Contains(errb.String(), "already exists") {
				t.Fatalf("second write: exit %d %s", code, errb)
			}
		})
	}
}

func TestInitCIErrors(t *testing.T) {
	chdirTemp(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"init", "ci"}, "name a CI system"},
		{[]string{"init", "ci", "githb"}, "did you mean github?"},
		{[]string{"init", "ci", "travis"}, "other CI systems run the same commands"},
		{[]string{"init", "ci", "gitlab", "--gate"}, "--gate writes the GitHub"},
		{[]string{"init", "ci", "github", "-f", "nope.yaml"}, "nope.yaml"},
		{[]string{"init", "ci", "github", "-f", "x.yaml", "https://a.example.com"}, "not both"},
		{[]string{"init", "ci", "github", "api.example.com"}, "has no scheme"},
		{[]string{"init", "ci", "github", "--sloo", "x"}, "did you mean --slo?"},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(tc.args); code != ExitUsage || !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q, want %q", tc.args, code, errb, tc.want)
		}
	}
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"init", "ci", "gitlab", "-o", "-"}); code != ExitOK || !strings.HasPrefix(out.String(), "# Made by `brench init ci gitlab`") {
		t.Fatalf("stdout: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(".gitlab-ci.yml"); err == nil {
		t.Fatal("-o - wrote a file")
	}
}

func TestInitTemplates(t *testing.T) {
	for _, tmpl := range initTemplates {
		for _, u := range []string{"", tmpl.defURL} {
			t.Run(tmpl.name+" "+u, func(t *testing.T) {
				chdirTemp(t)
				args := []string{"init", "--template", tmpl.name}
				if u != "" {
					args = append(args, u)
				}
				a, out, errb, _ := testApp(t)
				if code := a.Main(args); code != ExitOK {
					t.Fatalf("exit %d\n%s\n%s", code, out, errb)
				}
				text, err := os.ReadFile("brench.yaml")
				if err != nil {
					t.Fatal(err)
				}
				if err := validateTemplateConfig(string(text)); err != nil {
					t.Fatalf("%v\n%s", err, text)
				}
				if !strings.Contains(out.String(), "brench run -f brench.yaml --allow-private") {
					t.Fatalf("a loopback target needs --allow-private in the hint:\n%s", out)
				}
			})
		}
	}
	chdirTemp(t)
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"init", "--template=scenario", "https://staging.example.com/", "-o", "-"}); code != ExitOK {
		t.Fatalf("exit %d %s", code, errb)
	}
	for _, w := range []string{`url: "https://staging.example.com/login"`, "token: access_token", `Authorization: "Bearer {{.Vars.token}}"`, `name: "scenario staging.example.com"`} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("missing %q:\n%s", w, out)
		}
	}
	if strings.Contains(errb.String(), "--allow-private") {
		t.Fatalf("a public target needs no --allow-private:\n%s", errb)
	}
	for _, tc := range []struct {
		args []string
		want string
		code int
	}{
		{[]string{"init", "--template", "apu"}, "did you mean api?", ExitUsage},
		{[]string{"init", "--template"}, "needs a name", ExitUsage},
		{[]string{"init", "--template", "api", "-c", "5"}, "a template takes a URL, -o, --name and --force", ExitUsage},
		{[]string{"init", "--template", "ws", "http://x.example.com"}, "ws://", ExitUsage},
		{[]string{"init", "--template", "api", "a", "b"}, "at most one URL", ExitUsage},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(tc.args); code != tc.code || !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q, want %q", tc.args, code, errb, tc.want)
		}
	}
	a, out, _, _ = testApp(t)
	if code := a.Main([]string{"init", "--template", "list"}); code != ExitOK || !strings.Contains(out.String(), "scenario  log in") {
		t.Fatalf("list: %d %s", code, out)
	}
}
