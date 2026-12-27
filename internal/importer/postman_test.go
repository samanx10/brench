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
}
