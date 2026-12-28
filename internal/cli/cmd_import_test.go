package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// recorder is a target that remembers the last request it saw.
type recorder struct {
	mu      sync.Mutex
	method  string
	path    string
	query   string
	headers http.Header
	body    string
	n       int
}

func (r *recorder) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.method, r.path, r.query, r.headers, r.body = req.Method, req.URL.Path, req.URL.RawQuery, req.Header.Clone(), string(b)
		r.n++
		r.mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCurlRunsTheRequest(t *testing.T) {
	var rec recorder
	srv := rec.server(t)
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"curl", "-c", "1", "-d", "1s", "--allow-private", "-q", "--",
		"curl", "-X", "PUT", srv.URL + "/items?x=1", "-H", "X-Trace: abc", "-H", "Authorization: Bearer s3cret-token",
		"--json", `{"name":"widget"}`, "-sS", "--compressed"})
	if code != ExitOK {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errb)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.n == 0 || rec.method != "PUT" || rec.path != "/items" || rec.query != "x=1" {
		t.Fatalf("target saw %d requests, last %s %s?%s", rec.n, rec.method, rec.path, rec.query)
	}
	if rec.body != `{"name":"widget"}` || rec.headers.Get("Content-Type") != "application/json" || rec.headers.Get("X-Trace") != "abc" {
		t.Fatalf("body %q headers %v", rec.body, rec.headers)
	}
	if rec.headers.Get("Authorization") != "Bearer s3cret-token" {
		t.Fatal("the run must send the real secret")
	}
	if strings.Contains(out.String()+errb.String(), "s3cret") {
		t.Fatalf("secret printed:\n%s\n%s", out, errb)
	}
	if !strings.Contains(errb.String(), "--compressed") {
		t.Fatalf("expected a note about --compressed, stderr: %s", errb)
	}
}

func TestCurlPastedCommandAndStdin(t *testing.T) {
	var rec recorder
	srv := rec.server(t)
	pasted := "curl '" + srv.URL + "/p' \\\n  -H 'X-From: paste' \\\n  --data-raw 'a=1'"

	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"curl", "-c", "1", "-d", "1s", "--allow-private", "-q", "--", pasted}); code != ExitOK {
		t.Fatalf("pasted: exit %d\n%s\n%s", code, out, errb)
	}
	rec.mu.Lock()
	if rec.method != "POST" || rec.headers.Get("X-From") != "paste" || rec.body != "a=1" {
		t.Fatalf("pasted: %s %v %q", rec.method, rec.headers, rec.body)
	}
	rec.mu.Unlock()

	a, out, errb, _ = testApp(t)
	cmdExe := `curl ^"` + srv.URL + `/w^" -H ^"X-From: cmd^" -X DELETE`
	a.stdin = strings.NewReader(cmdExe)
	if code := a.Main([]string{"curl", "-c", "1", "-d", "1s", "--allow-private", "-q", "--", "-"}); code != ExitOK {
		t.Fatalf("stdin: exit %d\n%s\n%s", code, out, errb)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.method != "DELETE" || rec.path != "/w" || rec.headers.Get("X-From") != "cmd" {
		t.Fatalf("stdin: %s %s %v", rec.method, rec.path, rec.headers)
	}
}

func TestCurlPrintConfig(t *testing.T) {
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"curl", "-c", "25", "--rate", "100", "--print-config", "--",
		"curl", "https://api.example.com/me?api_key=k-123", "-H", "Authorization: Bearer tok-456", "-b", "sid=sess-789"})
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	y := out.String()
	for _, secret := range []string{"k-123", "tok-456", "sess-789"} {
		if strings.Contains(y+errb.String(), secret) {
			t.Fatalf("secret %s printed:\n%s\n%s", secret, y, errb)
		}
	}
	for _, want := range []string{"Bearer ${env:TOKEN}", "api_key=${env:API_KEY}", "Cookie: ${env:COOKIE}", "workers: 25", "requestsPerSecond: 100"} {
		if !strings.Contains(y, want) {
			t.Fatalf("printed config lacks %q:\n%s", want, y)
		}
	}
	// The printed file loads strictly and the placeholders fill in.
	path := filepath.Join(t.TempDir(), "me.yaml")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"TOKEN": "tok-456", "API_KEY": "k-123", "COOKIE": "sid=sess-789"}
	cfg, err := LoadConfigFileEnv(path, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Headers["Authorization"] != "Bearer tok-456" || cfg.URL != "https://api.example.com/me?api_key=k-123" || cfg.Workers != 25 {
		t.Fatalf("loaded %+v", cfg)
	}
	if _, err := LoadConfigFileEnv(path, func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), "API_KEY") {
		t.Fatalf("missing variable: %v", err)
	}

	a, out, _, _ = testApp(t)
	if code := a.Main([]string{"curl", "--print-config", "--show-secrets", "https://api.example.com/me", "-H", "Authorization: Bearer tok-456"}); code != ExitOK {
		t.Fatalf("show-secrets: exit %d", code)
	}
	if !strings.Contains(out.String(), "Bearer tok-456") {
		t.Fatalf("--show-secrets should keep the token:\n%s", out)
	}
	if strings.Contains(out.String(), "--allow-private") {
		t.Fatalf("a public target needs no --allow-private:\n%s", out)
	}

	// a local target: the suggested command can run it, as brench import's does
	a, out, _, _ = testApp(t)
	if code := a.Main([]string{"curl", "--print-config", "--", "curl", "http://127.0.0.1:8080/health"}); code != ExitOK {
		t.Fatalf("local: exit %d", code)
	}
	if !strings.Contains(out.String(), "# Run it: brench run -f FILE --allow-private (") {
		t.Fatalf("no --allow-private for a loopback target:\n%s", out)
	}
}

func TestCurlUsageErrors(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"curl", "https://a.example.com", "--", "curl", "https://b.example.com"}, "the URL comes from the curl command"},
		{[]string{"curl", "-f", "x.yaml", "--", "curl", "https://b.example.com"}, "drop -f"},
		{[]string{"curl", "--", "curl", "-F", "a=@b", "https://b.example.com"}, "-F a=@b"},
		{[]string{"curl", "--", "curl", "--reqest", "POST", "https://b.example.com"}, "did you mean --request?"},
		{[]string{"curl", "--", "curl"}, "no URL"},
	}
	for _, tc := range cases {
		a, _, errb, _ := testApp(t)
		if code := a.Main(tc.args); code != ExitUsage || !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q, want %q", tc.args, code, errb, tc.want)
		}
	}
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"curl"}); code != ExitOK || !strings.Contains(out.String(), "brench curl") {
		t.Fatalf("bare brench curl should print help: %d", code)
	}
	a, out, _, _ = testApp(t)
	if code := a.Main([]string{"help", "import"}); code != ExitOK || !strings.Contains(out.String(), "openapi") {
		t.Fatalf("help import: %d", code)
	}
}

func TestImportCommands(t *testing.T) {
	dir := t.TempDir()
	harOut := filepath.Join(dir, "session.yaml")
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"import", "har", filepath.Join("..", "importer", "testdata", "session.har"), "-o", harOut, "--include-host", "api.example.com"}); code != ExitOK {
		t.Fatalf("import har: exit %d\n%s", code, errb)
	}
	if out.Len() != 0 || !strings.Contains(errb.String(), "wrote ") || !strings.Contains(errb.String(), "skipped OPTIONS") {
		t.Fatalf("stdout %q stderr %q", out, errb)
	}
	data, _ := os.ReadFile(harOut)
	if strings.Contains(string(data), "fake-token-123") {
		t.Fatal("secret in the imported HAR config")
	}
	env := map[string]string{"TOKEN": "t", "TOKEN_2": "t2", "COOKIE": "c=1", "PASSWORD": "p", "X_API_KEY": "k"}
	cfg, err := LoadConfigFileEnv(harOut, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Scenario == nil || cfg.Scenario.Mode != "sequence" || len(cfg.Scenario.Steps) != 5 || cfg.Name != "session" || cfg.DurationSeconds != 30 {
		t.Fatalf("imported %+v", cfg)
	}

	a, out, errb, _ = testApp(t)
	if code := a.Main([]string{"import", "openapi", filepath.Join("..", "importer", "testdata", "petstore.yaml"), "--methods", "GET,POST", "--param", "q=x", "--no-generate"}); code != ExitOK {
		t.Fatalf("import openapi: exit %d\n%s", code, errb)
	}
	if !strings.Contains(out.String(), "name: createPet") || !strings.Contains(out.String(), "name: search") ||
		!strings.Contains(errb.String(), "skipped GET /owners/{ownerId}/pets") || !strings.Contains(errb.String(), "TOKEN") {
		t.Fatalf("stdout:\n%s\nstderr:\n%s", out, errb)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"import", "opnapi", "x"}, "did you mean 'brench import openapi'"},
		{[]string{"import", "har"}, "want one file"},
		{[]string{"import", "har", "missing.har"}, "missing.har"},
		{[]string{"import", "har", "x.har", "--wieghted"}, "did you mean --weighted?"}, //nolint:misspell // the typo is the test input
		{[]string{"import", "openapi", "x.yaml", "--max-steps", "50"}, "--max-steps"},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(tc.args); code != ExitUsage || !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q, want %q", tc.args, code, errb, tc.want)
		}
	}
}

func TestCurlPrintConfigGlobAndForm(t *testing.T) {
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"curl", "--print-config", "--", "curl", "https://api.example.com/items/[1-3]"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	path := filepath.Join(t.TempDir(), "glob.yaml")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfigFile(path)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if cfg.Scenario == nil || len(cfg.Scenario.Steps) != 3 || cfg.Scenario.Steps[2].URL != "https://api.example.com/items/3" {
		t.Fatalf("glob config %+v\n%s", cfg, out)
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "up.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, out, errb, _ = testApp(t)
	if code := a.Main([]string{"curl", "--print-config", "--", "curl", "-F", "f=@" + file, "-F", "n=1", "https://api.example.com/up"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	path = filepath.Join(dir, "form.yaml")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Method != "POST" || !strings.HasPrefix(cfg.Headers["Content-Type"], "multipart/form-data; boundary=") ||
		!strings.Contains(cfg.Body, "filename=\"up.txt\"\r\nContent-Type: text/plain\r\n\r\nhello\r\n") {
		t.Fatalf("form config %+v", cfg)
	}
}

// TestImportOpenAPIFromURL: a spec given as a URL is fetched with the run's
// safety rules (loopback refused without --allow-private), its relative
// server URL and $refs on its own host resolve against it, a $ref to
// another host still needs --allow-remote-refs, and a HAR URL is refused.
func TestImportOpenAPIFromURL(t *testing.T) {
	var hits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/specs/api.yaml", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `openapi: 3.0.3
info: {title: Remote API}
servers: [{url: /v1}]
paths:
  /pets/{id}:
    get:
      operationId: getPet
      parameters:
        - {name: id, in: path, required: true, schema: {$ref: 'common.yaml#/Id'}}
`)
	})
	mux.HandleFunc("/specs/common.yaml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "Id: {type: integer, minimum: 42, maximum: 42}\n")
	})
	mux.HandleFunc("/specs/other.yaml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `openapi: 3.0.3
servers: [{url: https://api.example.com}]
paths:
  /x:
    get:
      parameters:
        - {name: id, in: query, required: true, schema: {$ref: 'http://localhost:1/far.yaml#/Id'}}
`)
	})
	mux.HandleFunc("/specs/big.yaml", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("#"), 4<<20+10))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"import", "openapi", srv.URL + "/specs/api.yaml"}); code != ExitUsage || !strings.Contains(errb.String(), "fetching") || hits.Load() != 0 {
		t.Fatalf("loopback without --allow-private: exit %d hits %d: %s", code, hits.Load(), errb)
	}
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"import", "openapi", srv.URL + "/specs/api.yaml", "--allow-private"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(out.String(), "url: "+srv.URL+"/v1/pets/42") || !strings.Contains(out.String(), "from api.yaml") || !strings.Contains(out.String(), "name: Remote API") {
		t.Fatalf("config:\n%s", out)
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"import", "openapi", srv.URL + "/specs/other.yaml", "--allow-private"}); code != ExitUsage || !strings.Contains(errb.String(), "--allow-remote-refs") {
		t.Fatalf("other host: exit %d: %s", code, errb)
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"import", "openapi", srv.URL + "/specs/big.yaml", "--allow-private"}); code != ExitUsage || !strings.Contains(errb.String(), "larger than 4 MiB") {
		t.Fatalf("big: exit %d: %s", code, errb)
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"import", "har", srv.URL + "/x.har"}); code != ExitUsage || !strings.Contains(errb.String(), "is a URL") {
		t.Fatalf("har url: exit %d: %s", code, errb)
	}
}
