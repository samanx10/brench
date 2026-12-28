package importer

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pmFixture(t *testing.T, p ...string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(append([]string{"testdata"}, p...)...))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestImportPostmanGolden(t *testing.T) {
	coll := pmFixture(t, "postman", "shop.postman_collection.json")
	env := pmFixture(t, "postman", "staging.postman_environment.json")
	for _, tc := range []struct {
		golden string
		o      PostmanOptions
	}{
		{"postman.golden.yaml", PostmanOptions{}},
		{"postman.staging.golden.yaml", PostmanOptions{Environment: env}},
		{"postman.folder.golden.yaml", PostmanOptions{Environment: env, Folder: "Products"}},
		// the same environment and collection saved with a byte order mark
		{"postman.staging.golden.yaml", PostmanOptions{Environment: append([]byte("\xef\xbb\xbf"), env...)}},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			res, err := ImportPostman(coll, tc.o)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, tc.golden, renderAPI(t, res))
		})
	}
}

func TestImportPostmanNeverWritesSecretValues(t *testing.T) {
	coll := pmFixture(t, "postman", "shop.postman_collection.json")
	env := pmFixture(t, "postman", "staging.postman_environment.json")
	for _, show := range []bool{false, true} {
		res, err := ImportPostman(coll, PostmanOptions{Environment: env, APIOptions: APIOptions{ShowSecrets: show}})
		if err != nil {
			t.Fatal(err)
		}
		out := renderAPI(t, res)
		if bytes.Contains(out, []byte("staging-password-value")) {
			t.Fatalf("show %v: a secret environment value reached the output:\n%s", show, out)
		}
		// A default-type value with a secret-looking name is a placeholder
		// unless the user asks to keep it.
		if got := bytes.Contains(out, []byte("pk-live-abcdef123456")); got != show {
			t.Fatalf("show %v: partner key written = %v:\n%s", show, got, out)
		}
	}
}

func TestImportPostmanErrors(t *testing.T) {
	coll := pmFixture(t, "postman", "shop.postman_collection.json")
	for _, tc := range []struct {
		name string
		data []byte
		o    PostmanOptions
		want string
	}{
		{"not json", []byte("<xml/>"), PostmanOptions{}, "not a Postman collection"},
		{"v1", []byte(`{"info":{"schema":"https://schema.getpostman.com/json/collection/v1.0.0/collection.json"},"item":[{}]}`), PostmanOptions{}, "v2.0 and v2.1"},
		{"empty", []byte(`{"info":{"name":"x"},"item":[]}`), PostmanOptions{}, "no requests"},
		{"bad env", coll, PostmanOptions{Environment: []byte(`{"a":1}`)}, "not a Postman environment"},
		{"folder", coll, PostmanOptions{Folder: "Prodcts"}, "did you mean Products?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ImportPostman(tc.data, tc.o)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}
}

func TestReadScript(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		roots []string
		sets  map[string]string
		stat  string
		rest  int
	}{
		{"jetbrains", []string{`client.global.set("t", response.body.data.token);`, `client.assert(response.status === 201, "x")`}, []string{"response.body"}, map[string]string{"t": "data.token"}, "201", 0},
		{"postman alias", []string{`const d = pm.response.json();`, `pm.environment.set('id', d.items[0].id)`}, []string{"pm.response.json()"}, map[string]string{"id": "items.0.id"}, "", 0},
		{"postman header", []string{`pm.globals.set("loc", pm.response.headers.get("Location"))`}, nil, map[string]string{"loc": "header:Location"}, "", 0},
		{"wrappers only", []string{`pm.test("Status", function () {`, `pm.expect(pm.response.code).to.eql(200);`, `});`}, nil, nil, "200", 0},
		{"unknown kept", []string{`postman.setNextRequest("x")`, `if (a) { b() }`}, nil, nil, "", 2},
		{"bruno", []string{`bru.setVar("email", res.body.email);`, `expect(res.status).to.equal(200);`}, []string{"res.body"}, map[string]string{"email": "email"}, "200", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r apiRequest
			rest := readScript(tc.lines, &r, tc.roots...)
			if len(rest) != tc.rest || r.Status != tc.stat || len(r.Sets) != len(tc.sets) {
				t.Fatalf("rest %v status %q sets %v", rest, r.Status, r.Sets)
			}
			for k, v := range tc.sets {
				if r.Sets[k] != v {
					t.Fatalf("sets %v, want %v", r.Sets, tc.sets)
				}
			}
		})
	}
}

func TestImportBrunoGolden(t *testing.T) {
	dir := filepath.Join("testdata", "bruno")
	for _, tc := range []struct {
		golden string
		o      BrunoOptions
	}{
		{"bruno.local.golden.yaml", BrunoOptions{Env: "local"}},
		{"bruno.prod.users.golden.yaml", BrunoOptions{Env: "prod", Folder: "Users"}},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			res, err := ImportBruno(dir, tc.o)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, tc.golden, renderAPI(t, res))
		})
	}
}

func TestImportBrunoErrors(t *testing.T) {
	dir := filepath.Join("testdata", "bruno")
	for _, tc := range []struct {
		name, dir string
		o         BrunoOptions
		want      string
	}{
		{"env", dir, BrunoOptions{Env: "lcoal"}, "did you mean local?"},
		{"file", filepath.Join(dir, "login.bru"), BrunoOptions{}, "not one .bru file"},
		{"no host without env", dir, BrunoOptions{}, "pick an environment with --env (environments: local, prod)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ImportBruno(tc.dir, tc.o)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseBru(t *testing.T) {
	f, err := parseBru("meta {\n  name: x\n}\n\nbody:json {\n  {\n    \"a\": 1\n  }\n}\nvars:secret [\n  a,\n  b\n]\n")
	if err != nil {
		t.Fatal(err)
	}
	if f.get("meta", "name") != "x" || f.blocks["body:json"] != "{\n  \"a\": 1\n}" || !strings.Contains(f.blocks["vars:secret"], "b") {
		t.Fatalf("%#v", f.blocks)
	}
	if _, err := parseBru("meta {\n  name: x\n"); err == nil || !strings.Contains(err.Error(), "not closed") {
		t.Fatalf("err %v", err)
	}
	if _, err := parseBru("hello\n"); err == nil || !strings.Contains(err.Error(), "want a block") {
		t.Fatalf("err %v", err)
	}
	// saved by a Windows editor: a byte order mark and CRLF lines
	if f, err := parseBru("\xef\xbb\xbfmeta {\r\n  name: x\r\n}\r\n"); err != nil || f.get("meta", "name") != "x" {
		t.Fatalf("BOM and CRLF: %#v %v", f.blocks, err)
	}
}

// TestImportPostmanTestsGolden: a collection modelled on Postman's own test
// script examples: pm.test blocks, chai assertions, the old tests[] API,
// time variables and a form-data body with variables and a file part.
func TestImportPostmanTestsGolden(t *testing.T) {
	coll := pmFixture(t, "postman", "users-tests.postman_collection.json")
	res, err := ImportPostman(coll, PostmanOptions{Dir: filepath.Join("testdata", "postman")})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "postman.tests.golden.yaml", renderAPI(t, res))
}

// TestImportBrunoFoldersGolden: folder.bru headers and auth apply to the
// requests inside (a request's header wins over its folder's, a folder's
// over the collection's), auth: inherit finds the nearest folder with its
// own auth, multipart-form bodies read their files, assert lines become
// checks.
func TestImportBrunoFoldersGolden(t *testing.T) {
	res, err := ImportBruno(filepath.Join("testdata", "bruno-shop"), BrunoOptions{Env: "local"})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "bruno.shop.golden.yaml", renderAPI(t, res))
}

// TestImportPostmanRawLanguageAndV20Auth: a raw body gets the Content-Type
// of its language (XML was sent as text/plain), and auth settings written
// as an object (v2.0 collections) are read (the request was skipped).
func TestImportPostmanRawLanguageAndV20Auth(t *testing.T) {
	coll := []byte(`{"info": {"name": "x", "schema": "https://schema.getpostman.com/json/collection/v2.0.0/collection.json"},
 "item": [
  {"name": "xml", "request": {"method": "POST", "body": {"mode": "raw", "raw": "<a/>", "options": {"raw": {"language": "xml"}}}, "url": "https://api.example.com/a",
    "auth": {"type": "bearer", "bearer": {"token": "t0k3n-value"}}}},
  {"name": "text", "request": {"method": "POST", "body": {"mode": "raw", "raw": "hi", "options": {"raw": {"language": "text"}}}, "url": "https://api.example.com/b",
    "auth": {"type": "basic", "basic": {"username": "u", "password": "p"}}}}
 ]}`)
	res, err := ImportPostman(coll, PostmanOptions{APIOptions: APIOptions{ShowSecrets: true}})
	if err != nil || len(res.Skipped) > 0 {
		t.Fatal(err, res.Skipped)
	}
	st := res.Config.Scenario.Steps
	if st[0].Headers["Content-Type"] != "application/xml" || st[0].Headers["Authorization"] != "Bearer t0k3n-value" {
		t.Errorf("xml: %v", st[0].Headers)
	}
	if st[1].Headers["Content-Type"] != "text/plain" || st[1].Headers["Authorization"] != "Basic dTpw" {
		t.Errorf("text: %v", st[1].Headers)
	}
}

// TestImportBrunoProcessEnvInEnvironment: {{process.env.X}} in an
// environment file becomes ${env:X} (it was ${env:PROCESS_ENV_X}).
func TestImportBrunoProcessEnvInEnvironment(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "environments"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "environments", "dev.bru"), []byte("vars {\n  host: https://api.example.com\n  key: {{process.env.API_KEY}}\n}\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "one.bru"), []byte("get {\n  url: {{host}}/x\n  body: none\n  auth: none\n}\n\nheaders {\n  X-Key: {{key}}\n}\n"), 0o600)
	// Also without --show-secrets: "key" looks secret, but its value is
	// already an environment variable, whose name it keeps.
	for _, show := range []bool{true, false} {
		res, err := ImportBruno(dir, BrunoOptions{Env: "dev", APIOptions: APIOptions{ShowSecrets: show}})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Config.Headers["X-Key"]; got != "${env:API_KEY}" {
			t.Fatalf("show %v: X-Key %q (env %v)", show, got, res.Env)
		}
	}
}

// TestPostmanValuesSentAsPostmanSends: an x-www-form-urlencoded value
// with & or = stays one value, a query written with a space is encoded
// (Go would send it as a broken request line), and OAuth 2.0 uses the
// collection's header prefix or the query, as Postman does.
func TestPostmanValuesSentAsPostmanSends(t *testing.T) {
	coll := `{"info":{"name":"x","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
	"item":[
	 {"name":"form","request":{"method":"PUT","url":"https://api.example.com/p","body":{"mode":"urlencoded","urlencoded":[
	   {"key":"displayName","value":"Ada L & co"},{"key":"eq","value":"a=b"},{"key":"off","value":"x","disabled":true}]}}},
	 {"name":"search","request":{"method":"GET","url":{"raw":"https://api.example.com/users?q=ada lovelace","host":["api","example","com"],"protocol":"https","path":["users"],
	   "query":[{"key":"q","value":"ada lovelace"},{"key":"city","value":"Zürich"}]}}},
	 {"name":"prefix","request":{"method":"GET","url":"https://api.example.com/me","auth":{"type":"oauth2","oauth2":[{"key":"headerPrefix","value":"Token"},{"key":"accessToken","value":"abc"}]}}},
	 {"name":"query","request":{"method":"GET","url":"https://api.example.com/q?x=1","auth":{"type":"oauth2","oauth2":[{"key":"addTokenTo","value":"queryParams"},{"key":"accessToken","value":"abc"}]}}}
	]}`
	res, err := ImportPostman([]byte(coll), PostmanOptions{APIOptions: APIOptions{ShowSecrets: true}})
	if err != nil {
		t.Fatal(err)
	}
	steps := res.Config.Scenario.Steps
	if got := steps[0].Body; got != "displayName=Ada+L+%26+co&eq=a%3Db" {
		t.Errorf("form body %q", got)
	}
	if got := steps[1].URL; got != "https://api.example.com/users?q=ada%20lovelace&city=Z%C3%BCrich" {
		t.Errorf("search URL %q", got)
	}
	if got := steps[2].Headers["Authorization"]; got != "Token abc" {
		t.Errorf("oauth2 prefix: Authorization %q", got)
	}
	if got := steps[3].URL; got != "https://api.example.com/q?x=1&access_token=abc" || steps[3].Headers["Authorization"] != "" {
		t.Errorf("oauth2 query: URL %q, Authorization %q", got, steps[3].Headers["Authorization"])
	}
}
