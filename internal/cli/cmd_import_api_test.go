package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
)

// Every config the new imports write loads like brench run -f loads it, and
// passes the engine's checks.
func TestImportAPIConfigsLoad(t *testing.T) {
	td := filepath.Join("..", "importer", "testdata")
	for _, tc := range []struct {
		name string
		args []string
		want []string // on stderr
	}{
		{"http dev", []string{"http", filepath.Join(td, "httpfile", "api.http"), "--env", "dev"},
			[]string{"chained auth_token = token of step 2", "not imported: request 2 (login)", "skipped request 7", "--allow-private"}},
		{"http staging weighted", []string{"http", filepath.Join(td, "httpfile", "api.http"), "--env", "staging", "--weighted"}, nil},
		{"http single", []string{"http", filepath.Join(td, "httpfile", "single.http")}, []string{"set TOKEN before running"}},
		{"postman", []string{"postman", filepath.Join(td, "postman", "shop.postman_collection.json"), "-e", filepath.Join(td, "postman", "staging.postman_environment.json")},
			[]string{"chained userId = user.id of step 1", "auth type awsv4 was not imported"}},
		{"postman folder", []string{"postman", filepath.Join(td, "postman", "shop.postman_collection.json"), "--environment", filepath.Join(td, "postman", "staging.postman_environment.json"), "--folder", "Products"}, nil},
		{"bruno", []string{"bruno", filepath.Join(td, "bruno"), "--env", "local"}, []string{"chained token", "--allow-private"}},
		{"bru alias", []string{"bru", filepath.Join(td, "bruno"), "--env", "prod", "--folder", "users"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "x.yaml")
			a, _, errb, _ := testApp(t)
			if code := a.Main(append(append([]string{"import"}, tc.args...), "-o", out)); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, errb)
			}
			for _, w := range tc.want {
				if !strings.Contains(errb.String(), w) {
					t.Errorf("stderr misses %q:\n%s", w, errb)
				}
			}
			cfg, err := LoadConfigFileEnv(out, func(string) string { return "x" })
			if err != nil {
				t.Fatal(err)
			}
			ro := runOptions{configPath: out, allowPrivate: true, set: map[string]bool{}}
			full, limits, _, err := ro.testConfig(func(string) string { return "x" })
			if err != nil {
				t.Fatal(err)
			}
			if err := loadtest.ValidateConfig(full, limits); err != nil {
				b, _ := os.ReadFile(out)
				t.Fatalf("%v\n%s", err, b)
			}
			_ = cfg
		})
	}
}

func TestImportAPIUsageErrors(t *testing.T) {
	td := filepath.Join("..", "importer", "testdata")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"import", "http"}, "want one file"},
		{[]string{"import", "http", "a.http", "b.http"}, "got 2 arguments"},
		{[]string{"import", "http", "https://x.example.com/a.http"}, "is a URL"},
		{[]string{"import", "http", filepath.Join(td, "httpfile", "api.http"), "--env", "stagin"}, "did you mean staging?"},
		{[]string{"import", "http", filepath.Join(td, "httpfile", "api.http")}, "pick an environment with --env"},
		{[]string{"import", "http", "x.http", "--evn", "dev"}, "did you mean --env?"},
		{[]string{"import", "postman", "missing.json"}, "missing.json"},
		{[]string{"import", "postman", filepath.Join(td, "postman", "shop.postman_collection.json"), "--env", "x"}, "--env"},
		{[]string{"import", "bruno", filepath.Join(td, "bruno"), "--env", "nope"}, "no such environment (local, prod)"},
		{[]string{"import", "bruno"}, "want one collection folder"},
		{[]string{"import", "insomnia", "x.json"}, "brench imports har, openapi, http, postman and bruno"},
		{[]string{"import", "postmn", "x.json"}, "did you mean 'brench import postman'"},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(tc.args); code != ExitUsage || !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q, want %q", tc.args, code, errb, tc.want)
		}
	}
}

// A .http file with a login whose handler sets a token: the imported
// scenario sends the token the server handed out, not a recorded one.
func TestImportHTTPFileRunsTheChain(t *testing.T) {
	var mu sync.Mutex
	var auths []string
	var logins int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/login":
			logins++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok-from-server"})
		case "/me":
			auths = append(auths, r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	httpFile := filepath.Join(dir, "api.http")
	text := "@base = " + srv.URL + "\n\n### login\nPOST {{base}}/login\nContent-Type: application/json\n\n{\"user\": \"demo\"}\n\n> {%\n  client.global.set(\"token\", response.body.token);\n%}\n\n### me\nGET {{base}}/me\nAuthorization: Bearer {{token}}\n"
	if err := os.WriteFile(httpFile, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(dir, "api.yaml")
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"import", "http", httpFile, "-o", cfgFile}); code != ExitOK {
		t.Fatalf("import: exit %d\n%s", code, errb)
	}
	if !strings.Contains(errb.String(), "brench run -f "+filepath.ToSlash(cfgFile)+" --allow-private") {
		t.Fatalf("the run hint should add --allow-private for 127.0.0.1:\n%s", errb)
	}
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "-f", cfgFile, "-c", "1", "-n", "4", "--allow-private", "-q"}); code != ExitOK {
		t.Fatalf("run: exit %d\n%s\n%s", code, out, errb)
	}
	mu.Lock()
	defer mu.Unlock()
	if logins == 0 || len(auths) == 0 {
		t.Fatalf("logins %d, /me %d", logins, len(auths))
	}
	for _, h := range auths {
		if h != "Bearer tok-from-server" {
			t.Fatalf("/me got Authorization %q", h)
		}
	}
}

func TestImportHARSummary(t *testing.T) {
	har := filepath.Join("..", "importer", "testdata", "sessionapp.har")
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"import", "har", har}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	if !strings.Contains(errb.String(), "summary: 4 values chained from 3 responses, 2 cookies in the cookie jar, 6 of 6 steps check the recorded status") ||
		!strings.Contains(out.String(), "- status: \"200\"") || !strings.Contains(out.String(), "Each step checks the status the recording got") {
		t.Fatalf("stdout:\n%s\nstderr:\n%s", out, errb)
	}
	a, out, errb, _ = testApp(t)
	if code := a.Main([]string{"import", "har", har, "--no-checks"}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	if strings.Contains(out.String(), "status:") || strings.Contains(errb.String(), "check the recorded status") {
		t.Fatalf("--no-checks: stdout:\n%s\nstderr:\n%s", out, errb)
	}
}
