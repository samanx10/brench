package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFindConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		files      []string
		want       string
		wantOthers []string
	}{
		"none":            {},
		"yaml":            {files: []string{"brench.yaml"}, want: "brench.yaml"},
		"yml":             {files: []string{"brench.yml"}, want: "brench.yml"},
		"json":            {files: []string{"brench.json"}, want: "brench.json"},
		"yaml beats json": {files: []string{"brench.json", "brench.yaml"}, want: "brench.yaml", wantOthers: []string{"brench.json"}},
		"other names":     {files: []string{"bench.yaml", "brench.toml"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, f), []byte("url: https://example.com/\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, others := findConfig(dir)
			if got != tc.want || !reflect.DeepEqual(others, tc.wantOthers) {
				t.Fatalf("findConfig = %q %v, want %q %v", got, others, tc.want, tc.wantOthers)
			}
		})
	}
	// A directory named brench.yaml is not a config.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "brench.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, _ := findConfig(dir); got != "" {
		t.Fatalf("a directory was taken for a config: %q", got)
	}
}

func TestDiscoverConfigOnlyWithoutTarget(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("brench.yaml", []byte("url: https://example.com/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		o    runOptions
		want string // configPath after discovery
	}{
		"nothing given": {o: runOptions{}, want: "brench.yaml"},
		"a URL":         {o: runOptions{url: "https://example.com/"}, want: ""},
		"a -f":          {o: runOptions{configPath: "other.yaml"}, want: "other.yaml"},
		"stdin":         {o: runOptions{configPath: "-"}, want: "-"},
	} {
		t.Run(name, func(t *testing.T) {
			o := tc.o
			note := o.discoverConfig()
			if o.configPath != tc.want {
				t.Fatalf("configPath = %q, want %q", o.configPath, tc.want)
			}
			if (note != "") != (tc.want == "brench.yaml") {
				t.Fatalf("note = %q", note)
			}
		})
	}
}

func TestRunFindsConfigInFolder(t *testing.T) {
	srv := target(t)
	t.Chdir(t.TempDir())
	if err := os.WriteFile("brench.yaml", []byte("url: "+srv.URL+"/\nworkers: 1\ndurationSeconds: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "--allow-private", "-q"}); code != ExitOK {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errb)
	}
	if !strings.Contains(errb.String(), "note: using brench.yaml from this folder") {
		t.Fatalf("no note naming the file:\n%s", errb)
	}
}

func TestRunNoConfigInFolderStillAsksForURL(t *testing.T) {
	t.Chdir(t.TempDir())
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"run"}); code != ExitUsage {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errb.String(), "missing URL") {
		t.Fatalf("stderr: %s", errb)
	}
}

func TestRunConfigFromStdin(t *testing.T) {
	srv := target(t)
	for name, text := range map[string]string{
		"yaml": "url: " + srv.URL + "/\nworkers: 1\ndurationSeconds: 1\n",
		"json": `{"url": "` + srv.URL + `/", "workers": 1, "durationSeconds": 1}`,
	} {
		t.Run(name, func(t *testing.T) {
			a, out, errb, _ := testApp(t)
			a.stdin = strings.NewReader(text)
			if code := a.Main([]string{"run", "-f", "-", "--allow-private", "-q"}); code != ExitOK {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errb)
			}
		})
	}
}

func TestConfigFromStdinErrors(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"empty":    {"  \n", "stdin was empty"},
		"typo":     {"url: https://example.com/\nworker: 3\n", "config file <stdin>: line 2: unknown field \"worker\" (did you mean \"workers\"?)"},
		"bad json": {"{\"url\": 1}", "config file <stdin>: line 1: url should be text"},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, errb, _ := testApp(t)
			a.stdin = strings.NewReader(tc.in)
			if code := a.Main([]string{"run", "-f", "-"}); code != ExitUsage {
				t.Fatalf("exit %d", code)
			}
			if !strings.Contains(errb.String(), tc.want) {
				t.Fatalf("stderr %q does not contain %q", errb, tc.want)
			}
		})
	}
}
