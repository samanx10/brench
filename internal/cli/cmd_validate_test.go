package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for n, text := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestValidate(t *testing.T) {
	dir := t.TempDir()
	writeTestFiles(t, dir, map[string]string{
		"good.yaml":   "url: http://127.0.0.1:8080/\nworkers: 2\nenvironments:\n  a: {workers: 3}\n  b: {baseUrl: https://b.example}\n",
		"typo.yaml":   "url: https://a.example/\nworker: 3\nscenario:\n  stepz: []\n",
		"limit.yaml":  "url: https://a.example/\nworkers: 999999\n",
		"env.yaml":    "url: https://a.example/\nheaders:\n  Authorization: Bearer ${env:TOKEN}\n  X: ${env:OTHER}\n  Y: ${env:OPT:-d}\n",
		"badenv.yaml": "url: https://a.example/\nenvironments:\n  bad: {timeout: forever}\n",
		"data.yaml":   "url: https://a.example/{{.Data.id}}\ndata: {file: missing.csv}\n",
		"j.json":      "{\"url\": \"https://a.example/\",\n \"rps\": 1}",
		"vars.yaml":   "scenario:\n  mode: sequence\n  steps:\n    - {name: item, url: \"https://a.example/i/{{.Vars.id}}\"}\n    - {name: new, url: \"https://a.example/new\", extract: {id: id}}\n",
		"envs.yaml":   "url: https://a.example/\nenvironments:\n  staging: {headers: {X: \"${env:STAGING_T}\"}}\n  prod: {headers: {X: \"${env:PROD_T}\"}}\n",
		"novar.yaml":  "url: \"https://a.example/i/{{.Vars.id}}\"\n",
	})
	for name, tc := range map[string]struct {
		args []string
		code int
		want []string
	}{
		"good":               {[]string{"good.yaml"}, ExitOK, []string{"ok    good.yaml\n", "ok    good.yaml (-e a)\n", "ok    good.yaml (-e b)\n"}},
		"one env":            {[]string{"good.yaml", "-e", "a"}, ExitOK, []string{"ok    good.yaml (-e a)\n"}},
		"unknown env":        {[]string{"good.yaml", "-e", "x"}, ExitUsage, []string{`has no environment "x"`}},
		"typos":              {[]string{"typo.yaml"}, ExitUsage, []string{`error typo.yaml:2: unknown field "worker" (did you mean "workers"?)`, `error typo.yaml:4: unknown field "stepz" (did you mean "steps"?)`}},
		"limit":              {[]string{"limit.yaml"}, ExitUsage, []string{"error limit.yaml: ", "MAX_WORKERS"}},
		"missing env":        {[]string{"env.yaml"}, ExitUsage, []string{"not set in your environment: OTHER, TOKEN ("}},
		"allow missing":      {[]string{"env.yaml", "--allow-missing-env"}, ExitOK, []string{"ok    env.yaml", "warn  env.yaml: not set, checked with a stand-in value: OTHER, TOKEN"}},
		"bad env":            {[]string{"badenv.yaml"}, ExitUsage, []string{"ok    badenv.yaml\n", `error badenv.yaml (-e bad): timeout: "forever" is not a duration`}},
		"data file":          {[]string{"data.yaml"}, ExitUsage, []string{"missing.csv"}},
		"json":               {[]string{"j.json"}, ExitUsage, []string{`error j.json: unknown field "rps" (did you mean "requestsPerSecond"?)`}},
		"several":            {[]string{"good.yaml", "typo.yaml"}, ExitUsage, []string{"ok    good.yaml\n", "error typo.yaml:2"}},
		"var order":          {[]string{"vars.yaml"}, ExitUsage, []string{`error vars.yaml: scenario step 0 (item): {{.Vars.id}} in the URL: no earlier step extracts "id" (step 1 (new) does, after this one;`}},
		"var unset":          {[]string{"novar.yaml"}, ExitUsage, []string{`error novar.yaml: {{.Vars.id}} in the URL: no step extracts "id"`}},
		"other env's secret": {[]string{"envs.yaml", "-e", "staging"}, ExitUsage, []string{"error envs.yaml (-e staging): not set in your environment: STAGING_T (set it,"}},
		"each env its own":   {[]string{"envs.yaml"}, ExitUsage, []string{"ok    envs.yaml\n", "(-e prod): not set in your environment: PROD_T (", "(-e staging): not set in your environment: STAGING_T ("}},
		"not found":          {[]string{"nope.yaml"}, ExitUsage, []string{"nope.yaml not found"}},
		"bad output":         {[]string{"good.yaml", "-o", "xml"}, ExitUsage, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(dir)
			a, out, errb, _ := testApp(t)
			if code := a.Main(append([]string{"validate"}, tc.args...)); code != tc.code {
				t.Fatalf("exit %d, want %d\n%s\n%s", code, tc.code, out, errb)
			}
			for _, w := range tc.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("output lacks %q:\n%s", w, out)
				}
			}
		})
	}
}

func TestValidateJSONAndDiscovery(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"validate"}); code != ExitUsage || !strings.Contains(errb.String(), "brench init") {
		t.Fatalf("no file: %d %s", code, errb)
	}
	writeTestFiles(t, dir, map[string]string{"brench.yaml": "url: https://a.example/\nworker: 1\n"})
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"validate", "-o", "json"}); code != ExitUsage {
		t.Fatalf("exit %d", code)
	}
	var got struct {
		OK    bool             `json:"ok"`
		Files []validateResult `json:"files"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got.OK || len(got.Files) != 1 || got.Files[0].File != "brench.yaml" || len(got.Files[0].Errors) != 1 || got.Files[0].Errors[0].Line != 2 {
		t.Fatalf("%+v", got)
	}
	a, out, _, _ = testApp(t)
	a.stdin = strings.NewReader(`{"url": "https://a.example/"}`)
	if code := a.Main([]string{"validate", "-"}); code != ExitOK || !strings.Contains(out.String(), "ok    <stdin>") {
		t.Fatalf("stdin: %d %s", code, out)
	}
}

func TestSplitErrors(t *testing.T) {
	got := splitErrors(errString("config file a.yaml: line 2: x; line 7: y"), "a.yaml")
	if len(got) != 2 || got[0] != (validateError{2, "x"}) || got[1] != (validateError{7, "y"}) {
		t.Fatalf("%+v", got)
	}
	got = splitErrors(errString("config file a.yaml: workers too high"), "a.yaml")
	if len(got) != 1 || got[0] != (validateError{0, "workers too high"}) {
		t.Fatalf("%+v", got)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// An environment's secrets are only needed to check that environment.
func TestValidateEnvironmentNeedsOnlyItsSecrets(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeTestFiles(t, dir, map[string]string{
		"envs.yaml": "url: https://a.example/\n# ${env:IN_A_COMMENT}\nenvironments:\n  staging: {headers: {X: \"${env:STAGING_T}\"}}\n  prod: {headers: {X: \"${env:PROD_T}\"}}\n",
	})
	a, out, errb, _ := testApp(t)
	a.getenv = func(k string) string { return map[string]string{"STAGING_T": "s"}[k] }
	if code := a.Main([]string{"validate", "envs.yaml", "-e", "staging"}); code != ExitOK {
		t.Fatalf("exit %d: the staging check needs only STAGING_T\n%s%s", code, out, errb)
	}
	if !strings.Contains(out.String(), "ok    envs.yaml (-e staging)") {
		t.Fatalf("output:\n%s", out)
	}
}

// brench init writes a commented "#   Authorization: ${env:TOKEN}" example;
// validate said "not set in your environment: TOKEN" for every config init
// wrote, though the run never reads a comment.
func TestValidateIgnoresPlaceholdersInComments(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, mode := range []string{"quick", "rate", "max"} {
		a, _, errb, _ := testApp(t)
		path := mode + ".yaml"
		if code := a.Main([]string{"init", "https://api.example.com/items", "--mode", mode, "-y", "-o", path}); code != ExitOK {
			t.Fatalf("init --mode %s: exit %d: %s", mode, code, errb)
		}
		a, out, errb, _ := testApp(t)
		if code := a.Main([]string{"validate", path}); code != ExitOK {
			t.Errorf("validate %s: exit %d\n%s%s", path, code, out, errb)
		}
	}
	writeTestFiles(t, dir, map[string]string{"c.yaml": "# ${env:A}\nurl: https://a.example/  # ${env:B}\nheaders:\n  X: \"${env:C}\" # ${env:D}\n"})
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"validate", "c.yaml"}); code != ExitUsage || !strings.Contains(out.String(), "not set in your environment: C (") {
		t.Errorf("exit %d, want only C missing:\n%s", code, out)
	}
}
