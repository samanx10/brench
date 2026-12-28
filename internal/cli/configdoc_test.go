package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func loadText(t *testing.T, text string, o loadOptions) (models.TestConfig, error) {
	t.Helper()
	isJSON := strings.HasPrefix(strings.TrimSpace(text), "{")
	return loadConfigData("brench.yaml", []byte(text), isJSON, ".", o)
}

const envConfig = `baseUrl: https://api.example.com
vars:
  tenant: acme
headers:
  Accept: application/json
duration: 30s
workers: 20
environments:
  local:
    baseUrl: http://127.0.0.1:8080
    allowPrivate: true
    vars:
      tenant: dev
  smoke:
    workers: 1
    durationSeconds: 2
    headers:
      X-Smoke: "1"
  staging:
    baseUrl: https://staging.example.com/v2
scenario:
  mode: sequence
  steps:
    - url: /health
    - url: /t/{{.Vars.tenant}}/items?q={{queryescape .Vars.tenant}}
`

func TestEnvironments(t *testing.T) {
	for name, tc := range map[string]struct {
		env                   string
		step0, step1          string
		workers, secs         int
		allowPrivate, smokeHd bool
	}{
		"base":    {"", "https://api.example.com/health", `https://api.example.com/t/acme/items?q={{queryescape "acme"}}`, 20, 30, false, false},
		"local":   {"local", "http://127.0.0.1:8080/health", `http://127.0.0.1:8080/t/dev/items?q={{queryescape "dev"}}`, 20, 30, true, false},
		"smoke":   {"smoke", "https://api.example.com/health", `https://api.example.com/t/acme/items?q={{queryescape "acme"}}`, 1, 2, false, true},
		"staging": {"staging", "https://staging.example.com/v2/health", `https://staging.example.com/v2/t/acme/items?q={{queryescape "acme"}}`, 20, 30, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			info := &configInfo{}
			cfg, err := loadText(t, envConfig, loadOptions{env: tc.env, info: info})
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Scenario.Steps[0].URL; got != tc.step0 {
				t.Errorf("step 0 url = %q, want %q", got, tc.step0)
			}
			if got := cfg.Scenario.Steps[1].URL; got != tc.step1 {
				t.Errorf("step 1 url = %q, want %q", got, tc.step1)
			}
			if cfg.Workers != tc.workers || cfg.DurationSeconds != tc.secs {
				t.Errorf("workers %d secs %d, want %d %d", cfg.Workers, cfg.DurationSeconds, tc.workers, tc.secs)
			}
			if info.allowPrivate != tc.allowPrivate {
				t.Errorf("allowPrivate = %v", info.allowPrivate)
			}
			if (cfg.Headers["X-Smoke"] == "1") != tc.smokeHd || cfg.Headers["Accept"] != "application/json" {
				t.Errorf("headers not merged: %v", cfg.Headers)
			}
			if strings.Join(info.envs, ",") != "local,smoke,staging" || info.env != tc.env {
				t.Errorf("info envs %v env %q", info.envs, info.env)
			}
		})
	}
}

func TestEnvironmentErrors(t *testing.T) {
	for name, tc := range map[string]struct{ text, env, want string }{
		"unknown":         {envConfig, "stagin", `has no environment "stagin" (did you mean "staging"?); it has: local, smoke, staging`},
		"none in file":    {"url: https://x.example/\n", "prod", "has no environments: section"},
		"typo in env":     {"url: https://x.example/\nenvironments:\n  a:\n    worker: 2\n", "", `line 4: unknown field "worker" (did you mean "workers"?)`},
		"bad type in env": {"url: https://x.example/\nenvironments:\n  a:\n    workers: many\n", "", `line 4: "many" should be a whole number`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadText(t, tc.text, loadOptions{env: tc.env})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
		})
	}
}

func TestBaseURLAndVars(t *testing.T) {
	for name, tc := range map[string]struct {
		text, want string // want: the top-level url, or the error
		env        map[string]string
	}{
		"base only":            {text: "baseUrl: https://api.example.com/\n", want: "https://api.example.com/"},
		"path":                 {text: "baseUrl: https://api.example.com/v1/\nurl: /users\n", want: "https://api.example.com/v1/users"},
		"bare path":            {text: "baseUrl: https://api.example.com/v1\nurl: users\n", want: "https://api.example.com/v1/users"},
		"query":                {text: "baseUrl: https://api.example.com\nurl: ?a=1\n", want: "https://api.example.com?a=1"},
		"full url kept":        {text: "baseUrl: https://api.example.com\nurl: https://other.example/x\n", want: "https://other.example/x"},
		"env in base":          {text: "baseUrl: ${env:API:-http://127.0.0.1:9000}\nurl: /x\n", want: "http://127.0.0.1:9000/x"},
		"env in base set":      {text: "baseUrl: ${env:API:-http://127.0.0.1:9000}\nurl: /x\n", env: map[string]string{"API": "https://prod.example"}, want: "https://prod.example/x"},
		"var in body":          {text: "url: https://a.example/\nvars: {who: ann}\nbody: '{\"u\":\"{{.Vars.who}}\"}'\n", want: "https://a.example/"},
		"var from env":         {text: "url: https://a.example/{{.Vars.k}}\nvars: {k: \"${env:K}\"}\n", env: map[string]string{"K": "v1"}, want: "https://a.example/v1"},
		"var in bare path":     {text: "baseUrl: https://a.example/v1\nurl: items/{{.Vars.q}}?q={{.Vars.q}}\nvars: {q: \"a&b c/d\"}\n", want: "https://a.example/v1/items/a&b%20c%2Fd?q=a%26b+c%2Fd"},
		"var in query only":    {text: "baseUrl: https://a.example\nurl: \"?x={{.Vars.q}}\"\nvars: {q: \"a&b\"}\n", want: "https://a.example?x=a%26b"},
		"other vars untouched": {text: "url: https://a.example/{{.Vars.other}}/{{.Vars.k}}\nvars: {k: x}\n", want: "https://a.example/{{.Vars.other}}/x"},
		"duration forms":       {text: "url: https://a.example/\nduration: 1m30s\ntimeout: 5\nwarmup: 2s\nrampUp: 1s\n", want: "https://a.example/"},
		"path without base":    {text: "url: /health\n", want: `url "/health" is a path: add baseUrl`},
		"step path no base":    {text: "scenario:\n  steps:\n    - url: /a\n", want: `scenario.steps[0].url "/a" is a path`},
		"template host":        {text: "baseUrl: https://{{.Vars.h}}\n", want: "cannot come from a template"},
		"relative base":        {text: "baseUrl: /api\n", want: "is not an absolute URL"},
		"ftp base":             {text: "baseUrl: ftp://a.example\n", want: "use http://, https://, ws:// or wss://"},
		"base with query":      {text: "baseUrl: https://a.example/?x=1\n", want: "leave the query out"},
		"grpc base":            {text: "protocol: grpc\nbaseUrl: https://a.example\n", want: "baseUrl is for HTTP and WebSocket"},
		"both durations":       {text: "url: https://a.example/\nduration: 10s\ndurationSeconds: 10\n", want: "duration and durationSeconds set the same thing"},
		"fraction in workers":  {text: "url: https://a.example/\nworkers: 1.5\n", want: `line 2: "1.5" should be a whole number`},
		"fraction in a step":   {text: "scenario:\n  steps:\n    - url: https://a.example/\n      weight: 2.5\n", want: `line 4: "2.5" should be a whole number`},
		"fraction of seconds":  {text: "url: https://a.example/\nduration: 1.5\n", want: "https://a.example/"},
		"bad duration":         {text: "url: https://a.example/\nduration: soon\n", want: `duration: "soon" is not a duration`},
		"zero duration":        {text: "url: https://a.example/\nduration: 0s\n", want: `duration: "0s" is zero, which would run the 10s default`},
		"zero timeout":         {text: "url: https://a.example/\ntimeout: 0\n", want: `timeout: "0" is zero`},
		"zero warmup is none":  {text: "url: https://a.example/\nwarmup: 0s\n", want: "https://a.example/"},
		"var also extracted":   {text: "vars: {token: x}\nscenario:\n  steps:\n    - url: https://a.example/\n      name: login\n      extract: {token: data.token}\n", want: `vars.token: scenario.steps[0] (login) also extracts "token"`},
		"bad var name":         {text: "url: https://a.example/\nvars: {a-b: x}\n", want: "vars.a-b: a var name is letters"},
		"unset env in var":     {text: "url: https://a.example/\nvars: {k: \"${env:NOPE}\"}\n", want: "vars.k: ${env:NOPE} is used but"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := loadText(t, tc.text, loadOptions{getenv: func(k string) string { return tc.env[k] }})
			isErr := !strings.HasPrefix(tc.want, "http")
			if isErr {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.URL != tc.want {
				t.Fatalf("url = %q, want %q", cfg.URL, tc.want)
			}
		})
	}
	chk, err := loadText(t, "url: https://a.example/\nvars: {who: ann}\ncheck: [{notContains: \"{{.Vars.who}}\"}, {contains: \"{{.Vars.who}}\"}]\n", loadOptions{})
	if err != nil || chk.Check[0].NotContains != "ann" || chk.Check[1].Contains != "ann" {
		t.Fatalf("vars in checks: %v %+v", err, chk.Check)
	}
	cfg, err := loadText(t, "url: https://a.example/\nvars: {who: ann}\nbody: '{\"u\":\"{{.Vars.who}}\"}'\nduration: 1m30s\ntimeout: 5\n", loadOptions{})
	if err != nil || cfg.Body != `{"u":"ann"}` || cfg.DurationSeconds != 90 || cfg.TimeoutSeconds != 5 {
		t.Fatalf("%v body %q secs %d timeout %d", err, cfg.Body, cfg.DurationSeconds, cfg.TimeoutSeconds)
	}
}

func TestJSONConfigDocKeys(t *testing.T) {
	text := `{"$schema": "https://example.com/brench.schema.json", "baseUrl": "https://a.example", "url": "/x", "duration": 15, "vars": {"a": "b"},
	 "environments": {"ci": {"duration": "3s"}}}`
	cfg, err := loadText(t, text, loadOptions{})
	if err != nil || cfg.URL != "https://a.example/x" || cfg.DurationSeconds != 15 {
		t.Fatalf("%v %+v", err, cfg)
	}
	cfg, err = loadText(t, text, loadOptions{env: "ci"})
	if err != nil || cfg.DurationSeconds != 3 {
		t.Fatalf("env ci: %v %d", err, cfg.DurationSeconds)
	}
}

func TestEnvironmentDurationFormsReplaceEachOther(t *testing.T) {
	text := "url: https://a.example/\nduration: 30s\nenvironments:\n  quick:\n    durationSeconds: 2\n  slow:\n    duration: 2m\n"
	for env, want := range map[string]int{"": 30, "quick": 2, "slow": 120} {
		cfg, err := loadText(t, text, loadOptions{env: env})
		if err != nil || cfg.DurationSeconds != want {
			t.Errorf("-e %q: %v %d, want %d", env, err, cfg.DurationSeconds, want)
		}
	}
}

func TestReadEnvFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "test.env")
	text := "# comment\n\nA=1\nexport B = two words \nC=\"quoted # not a comment\\n\"\nD='single $x'\nE=plain # a comment\nF=\n"
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := readEnvFile(p)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "1", "B": "two words", "C": "quoted # not a comment\n", "D": "single $x", "E": "plain", "F": ""}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
	for text, msg := range map[string]string{
		"A=1\nnot a line\n": "line 2: want NAME=value",
		"1A=x\n":            "line 1: want NAME=value",
		"S=\"open\n":        "has no closing",
		"S='open\n":         "has no closing quote",
	} {
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := readEnvFile(p)
		if err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: %v, want %q", text, err, msg)
		}
		if err != nil && strings.Contains(err.Error(), "open") && strings.Contains(err.Error(), "'open") {
			t.Errorf("error shows the value: %v", err)
		}
	}
	if _, err := readEnvFile(filepath.Join(dir, "missing.env")); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing file: %v", err)
	}
}

func TestEnvFileFillsPlaceholders(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "x.env")
	if err := os.WriteFile(envPath, []byte("TOKEN=from-file\nHOST=https://file.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "brench.yaml")
	if err := os.WriteFile(cfgPath, []byte("baseUrl: ${env:HOST}\nurl: /me\nheaders:\n  Authorization: Bearer ${env:TOKEN}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := runOptions{configPath: cfgPath, envFile: envPath, set: map[string]bool{}, info: &configInfo{}}
	// The environment beats the file.
	cfg, _, _, err := o.testConfig(func(k string) string { return map[string]string{"HOST": "https://shell.example"}[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.URL != "https://shell.example/me" || cfg.Headers["Authorization"] != "Bearer from-file" {
		t.Fatalf("url %q auth %q", cfg.URL, cfg.Headers["Authorization"])
	}
	if o.info.secrets["TOKEN"] != "from-file" || o.info.envFile != envPath {
		t.Fatalf("info %+v", o.info)
	}
}

func TestEnvFlagsNeedAConfig(t *testing.T) {
	for _, args := range [][]string{{"https://a.example/", "-e", "x"}, {"https://a.example/", "--env-file", "x.env"}} {
		o, err := parseRunArgs(args)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := o.testConfig(func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), "-f FILE") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestConfigAllowPrivate(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "brench.yaml")
	if err := os.WriteFile(p, []byte("url: http://127.0.0.1:1/\nallowPrivate: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := runOptions{configPath: p, set: map[string]bool{}, info: &configInfo{}}
	_, limits, notes, err := o.testConfig(func(string) string { return "" })
	if err != nil || !limits.AllowPrivate || len(notes) == 0 || !strings.Contains(notes[0], "allowPrivate: true in") {
		t.Fatalf("%v %v %v", err, limits.AllowPrivate, notes)
	}
}

func TestSubstituteVars(t *testing.T) {
	vars := map[string]string{"a": `x"y`, "b": "2", "sp": "a b/c&d", "tpl": "{{x}}"}
	for _, tc := range []struct {
		in, want string
		url      bool
	}{
		{"plain", "plain", false},
		{"{{.Vars.a}}", `x"y`, false},
		{"{{ .Vars.b }}-{{.Vars.c}}", `2-{{.Vars.c}}`, false},
		{"{{if .Vars.b}}y{{end}}", `{{if "2"}}y{{end}}`, false},
		{"{{upper (lower .Vars.b)}}", `{{upper (lower "2")}}`, false},
		{"{{.Data.x}} {{randInt 1 9}}", "{{.Data.x}} {{randInt 1 9}}", false},
		{`{{.Vars.b | printf "%s!"}}`, `{{"2" | printf "%s!"}}`, false},
		{"{{ broken", "{{ broken", false},
		{"{{range .Vars.list}}{{.}}{{end}}", "{{range .Vars.list}}{{.}}{{end}}", false},
		{"{{.Vars.tpl}}", `{{"{{x}}"}}`, false},
		{"{{.Vars.sp}}", "a b/c&d", false},
		{"https://h.example/{{.Vars.sp}}?q={{.Vars.sp}}#{{.Vars.sp}}", "https://h.example/a%20b%2Fc&d?q=a+b%2Fc%26d#a b/c&d", true},
	} {
		got, err := substituteVars(tc.in, vars, tc.url)
		if err != nil || got != tc.want {
			t.Errorf("substituteVars(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

// YAML anchors, aliases and merge keys keep their meaning in environments
// and benchmarks, which are merged node by node.
func TestAnchorsInEnvironmentsAndBenchmarks(t *testing.T) {
	text := "url: https://a.example/\nheaders: &h {X-A: \"1\"}\nworkers: 2\nenvironments:\n" +
		"  e1:\n    headers: *h\n    workers: 4\n" +
		"  e2: &e2\n    workers: 6\n    timeout: 3s\n" +
		"  e3: *e2\n" +
		"  e4:\n    <<: *e2\n    workers: 7\n"
	for env, want := range map[string]int{"e1": 4, "e3": 6, "e4": 7} {
		cfg, err := loadText(t, text, loadOptions{env: env})
		if err != nil {
			t.Fatalf("-e %s: %v", env, err)
		}
		if cfg.Workers != want || cfg.Headers["X-A"] != "1" {
			t.Errorf("-e %s: workers %d headers %v, want %d and X-A", env, cfg.Workers, cfg.Headers, want)
		}
		if env == "e4" && cfg.TimeoutSeconds != 3 {
			t.Errorf("-e e4: the merged timeout was lost: %d", cfg.TimeoutSeconds)
		}
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "brench.yaml")
	proj := "url: https://a.example/\nheaders: &h {X-A: \"1\"}\nbenchmarks:\n  b1: &b1 {workers: 2, headers: *h}\n  b2: *b1\n"
	if err := os.WriteFile(p, []byte(proj), 0o600); err != nil {
		t.Fatal(err)
	}
	pr, err := readProject(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"b1", "b2"} {
		cfg, err := pr.config(b, loadOptions{getenv: func(string) string { return "" }})
		if err != nil || cfg.Workers != 2 || cfg.Headers["X-A"] != "1" {
			t.Errorf("benchmark %s: %v workers %d headers %v", b, err, cfg.Workers, cfg.Headers)
		}
	}
}

// Top-level x-* keys hold YAML anchors, as in docker compose: ignored, in
// YAML and JSON (with every other error still on its line). Anywhere else
// they are still unknown fields.
func TestXKeysHoldAnchors(t *testing.T) {
	cfg, err := loadText(t, "x-common: &common\n  workers: 3\n  durationSeconds: 2\nx-auth: &auth\n  Authorization: Bearer t\nurl: https://a.example/\n<<: *common\nheaders: *auth\n", loadOptions{})
	if err != nil || cfg.Workers != 3 || cfg.DurationSeconds != 2 || cfg.Headers["Authorization"] != "Bearer t" {
		t.Fatalf("anchors: %+v %v", cfg, err)
	}
	if cfg, err := loadText(t, "{\n  \"x-a\": {\"k\": [1, 2]},\n  \"url\": \"https://a.example/\",\n  \"x-b\": 2\n}\n", loadOptions{}); err != nil || cfg.URL != "https://a.example/" {
		t.Fatalf("json x- keys: %+v %v", cfg, err)
	}
	for text, want := range map[string]string{
		"{\n  \"x-a\": 1,\n  \"url\": \"https://a.example/\",\n  \"workers\": 1.5\n}\n": "line 4: workers should be a whole number",
		"x-a: 1\nurl: https://a.example/\nworker: 2\n":                                  `line 3: unknown field "worker"`,
		"url: https://a.example/\nheaders:\n  x-a: 1\ntls:\n  x-b: 1\n":                 `line 5: unknown field "x-b" (x- keys, for YAML anchors, are ignored only at the top level)`,
	} {
		if _, err := loadText(t, text, loadOptions{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want %q", text, err, want)
		}
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "brench.yaml")
	if err := os.WriteFile(p, []byte("x-auth: &auth\n  Authorization: Bearer t\nbenchmarks:\n  a:\n    url: https://a.example/\n    headers: *auth\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pr, err := readProject(p)
	if err != nil || pr == nil {
		t.Fatalf("project: %v", err)
	}
	if cfg, err := pr.config("a", loadOptions{}); err != nil || cfg.Headers["Authorization"] != "Bearer t" {
		t.Fatalf("project benchmark: %+v %v", cfg, err)
	}
}

// A YAML 1.1 word for a boolean (yes, y, on) is refused: yaml.v3 read it as
// true, while YAML 1.2, JSON, the schema and editors read it as text. A
// number or true/false as a header value is kept as written.
func TestYAMLBooleansAreTrueOrFalse(t *testing.T) {
	for _, v := range []string{"yes", "Y", "on", "no", "off"} {
		if _, err := loadText(t, "url: https://a.example/\nallowPrivate: "+v+"\n", loadOptions{}); err == nil || !strings.Contains(err.Error(), `line 2: "`+v+`" should be true or false`) {
			t.Errorf("allowPrivate: %s: %v", v, err)
		}
	}
	for _, v := range []string{"true", "false", "True"} {
		if _, err := loadText(t, "url: https://a.example/\nallowPrivate: "+v+"\n", loadOptions{}); err != nil {
			t.Errorf("allowPrivate: %s: %v", v, err)
		}
	}
	cfg, err := loadText(t, "url: https://a.example/\nheaders:\n  X-Id: 5\n  X-F: 1.50\n  X-B: true\n", loadOptions{})
	if err != nil || cfg.Headers["X-Id"] != "5" || cfg.Headers["X-F"] != "1.50" || cfg.Headers["X-B"] != "true" {
		t.Fatalf("header values: %v %v", cfg.Headers, err)
	}
}

// A limit error names the key the file used: duration: 2h is "duration in
// a config file", not durationSeconds (which the file never wrote).
func TestLimitErrorsNameTheFileKey(t *testing.T) {
	dir := t.TempDir()
	for body, want := range map[string]string{
		"duration: 2h\n":               "(--duration/-d, duration in a config file)",
		"durationSeconds: 7200\n":      "(--duration/-d, durationSeconds in a config file)",
		"timeout: 2h\n":                "(--timeout, timeout in a config file)",
		"rampUp: 30s\nduration: 10s\n": "(--ramp, rampUp in a config file)",
	} {
		p := filepath.Join(dir, "c.yaml")
		if err := os.WriteFile(p, []byte("url: https://a.example/\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		usage(t, want, "run", "-f", p)
		a, out, _, _ := testApp(t)
		if code := a.Main([]string{"validate", p}); code != ExitUsage || !strings.Contains(out.String(), want) {
			t.Errorf("validate %q: exit %d\n%s", body, code, out)
		}
	}
}
