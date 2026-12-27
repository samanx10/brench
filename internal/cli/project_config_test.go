package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A project file (benchmarks:) found by discovery, with config-file keys
// (s16/config) at the top level, per benchmark and per environment.
func TestDiscoveredProjectWithEnvironments(t *testing.T) {
	srv := target(t)
	dir := t.TempDir()
	yaml := `# yaml-language-server: $schema=` + SchemaURL + `
$schema: ` + SchemaURL + `
baseUrl: ` + srv.URL + `
duration: 1s
workers: 1
allowPrivate: true
vars: {who: ada}
check:
  - status: [200, 201]
environments:
  staging:
    headers: {X-Env: staging}
benchmarks:
  home:
    url: /?who={{.Vars.who}}
  api:
    url: /api
    duration: 2s
    environments:
      staging:
        requestsPerSecond: 5
`
	if err := os.WriteFile(filepath.Join(dir, "brench.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	p, err := readProject("brench.yaml")
	if err != nil || p == nil {
		t.Fatalf("project: %v %v", p, err)
	}
	info := &configInfo{}
	cfg, err := p.config("api", loadOptions{env: "staging", getenv: func(string) string { return "" }, info: info})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.URL != srv.URL+"/api" || cfg.DurationSeconds != 2 || cfg.RequestsPerSecond != 5 || cfg.Headers["X-Env"] != "staging" ||
		cfg.Name != "api" || len(cfg.Check) != 1 || string(cfg.Check[0].Status) != "200,201" || !info.allowPrivate {
		t.Fatalf("api -e staging: %+v (info %+v)", cfg, info)
	}
	cfg, err = p.config("home", loadOptions{getenv: func(string) string { return "" }})
	if err != nil || cfg.URL != srv.URL+"/?who=ada" || cfg.DurationSeconds != 1 || cfg.RequestsPerSecond != 0 || cfg.Headers["X-Env"] != "" {
		t.Fatalf("home: %+v %v", cfg, err)
	}

	for _, tc := range []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{"discovered file needs a name", []string{"run", "-q"}, ExitUsage, "", "holds 2 benchmarks (home, api): name one"},
		{"run NAME -e", []string{"run", "api", "-e", "staging", "-d", "1s", "-q"}, ExitOK, "api completed, 5 requests", ""},
		{"bare NAME", []string{"home", "-n", "3", "-q"}, ExitOK, "home completed, 3 requests", ""},
		{"dry run of a benchmark", []string{"run", "api", "-e", "staging", "--dry-run"}, ExitOK, "X-Env: staging", ""},
		{"unknown environment", []string{"run", "api", "-e", "stagin"}, ExitUsage, "", `did you mean "staging"`},
		{"ls resolves baseUrl", []string{"ls", "--no-color"}, ExitOK, srv.URL + "/api", ""},
		{"validate every benchmark and environment", []string{"validate"}, ExitOK, "ok    brench.yaml (benchmark api, -e staging)", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, out, errb, _ := loopApp(t, map[string]string{"BRENCH_NO_SAVE": "1"})
			code := a.Main(tc.args)
			if code != tc.code || !strings.Contains(out.String(), tc.stdout) || !strings.Contains(errb.String(), tc.stderr) {
				t.Fatalf("code %d (want %d)\nstdout: %s\nstderr: %s", code, tc.code, out, errb)
			}
		})
	}
}

func TestProjectRejectsStdinAndTypos(t *testing.T) {
	a, _, errb, _ := loopApp(t, nil)
	a.stdin = strings.NewReader("url: http://x.example/\nbenchmarks:\n  a: {}\n")
	if code := a.Main([]string{"run", "-f", "-", "--dry-run"}); code != ExitUsage || !strings.Contains(errb.String(), "holds benchmarks") {
		t.Fatalf("stdin project: %d %s", code, errb)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "b.yaml")
	_ = os.WriteFile(p, []byte("benchmarks:\n  a:\n    baseUrl: http://x.example\n    duraton: 1s\n"), 0o600)
	if _, err := readProject(p); err == nil || !strings.Contains(err.Error(), `did you mean "duration"`) {
		t.Fatalf("typo in a benchmark: %v", err)
	}
}
