package importer

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renderAPI is what an http/postman/bruno golden file holds: the config,
// then env, skipped, chained, notes and unsupported lines as comments.
func renderAPI(t *testing.T, res APIResult) []byte {
	t.Helper()
	var b bytes.Buffer
	b.Write(render(t, res.Config, res.Env, res.Skipped))
	for _, c := range res.Chained {
		fmt.Fprintf(&b, "# chained %s\n", c)
	}
	for _, n := range res.Notes {
		fmt.Fprintf(&b, "# note: %s\n", n)
	}
	for _, u := range res.Unsupported {
		fmt.Fprintf(&b, "# not imported: %s\n", u)
	}
	return b.Bytes()
}

func importHTTPFixture(t *testing.T, file string, o HTTPFileOptions) (APIResult, error) {
	t.Helper()
	p := filepath.Join("testdata", "httpfile", file)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	o.Path = p
	return ImportHTTPFile(data, o)
}

func TestImportHTTPFileGolden(t *testing.T) {
	for _, tc := range []struct {
		golden string
		file   string
		o      HTTPFileOptions
	}{
		{"httpfile.dev.golden.yaml", "api.http", HTTPFileOptions{Env: "dev"}},
		{"httpfile.staging.golden.yaml", "api.http", HTTPFileOptions{Env: "staging"}},
		{"httpfile.weighted.golden.yaml", "api.http", HTTPFileOptions{Env: "dev", APIOptions: APIOptions{Weighted: true}}},
		{"httpfile.single.golden.yaml", "single.http", HTTPFileOptions{}},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			res, err := importHTTPFixture(t, tc.file, tc.o)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, tc.golden, renderAPI(t, res))
		})
	}
}

func TestImportHTTPFileWithoutEnvNamesTheEnvironments(t *testing.T) {
	res, err := importHTTPFixture(t, "api.http", HTTPFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "pick an environment with --env (environments: dev, staging)") {
		t.Fatalf("err %v", err)
	}
	if len(res.Skipped) != 8 || !strings.Contains(res.Skipped[0].Why, "{{baseUrl}}") {
		t.Fatalf("skipped %v", res.Skipped)
	}
}

func TestImportHTTPFileNeverWritesPrivateValues(t *testing.T) {
	for _, show := range []bool{false, true} {
		for _, env := range []string{"dev", "staging"} {
			res, err := importHTTPFixture(t, "api.http", HTTPFileOptions{Env: env, APIOptions: APIOptions{ShowSecrets: show}})
			if err != nil {
				t.Fatal(err)
			}
			out := renderAPI(t, res)
			if bytes.Contains(out, []byte("secret-value")) {
				t.Fatalf("env %s show %v: a private value reached the output:\n%s", env, show, out)
			}
			if !bytes.Contains(out, []byte("${env:PASSWORD}")) {
				t.Fatalf("env %s: no ${env:PASSWORD} placeholder:\n%s", env, out)
			}
		}
	}
}

func TestImportHTTPFileSecretsShownOnlyWhenAsked(t *testing.T) {
	res, err := importHTTPFixture(t, "single.http", HTTPFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Config.Headers["Authorization"] != "Bearer ${env:TOKEN}" || strings.Join(res.Env, ",") != "TOKEN" {
		t.Fatalf("redacted: %v env %v", res.Config.Headers, res.Env)
	}
	res, err = importHTTPFixture(t, "single.http", HTTPFileOptions{APIOptions: APIOptions{ShowSecrets: true}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Config.Headers["Authorization"] != "Bearer literal-token-123456" || len(res.Env) != 0 {
		t.Fatalf("shown: %v env %v", res.Config.Headers, res.Env)
	}
}

func TestImportHTTPFileCases(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		o          HTTPFileOptions
		want       []string // substrings of the rendered result
		err        string
	}{
		{name: "no method means GET, scheme defaults to http",
			text: "localhost:9000/ping\n",
			want: []string{"url: http://localhost:9000/ping", "method: GET"}},
		{name: "host header with a path-only URL",
			text: "GET /api/users HTTP/1.1\nHost: example.com\nAccept: */*\n",
			want: []string{"url: http://example.com/api/users", "Accept: '*/*'"}},
		{name: "host from an undefined variable is skipped, not templated",
			text: "GET {{host}}/a\n\n###\nGET https://ok.example.com/b\n",
			want: []string{"# skipped request 1: the scheme and host must be written out", "{{host}}", "url: https://ok.example.com/b"}},
		{name: "unknown variable after the host becomes a placeholder",
			text: "GET https://x.example.com/items/{{itemId}}\n",
			want: []string{"url: https://x.example.com/items/${env:ITEMID}", "# env: ITEMID", "{{itemId}} has no value in the file"}},
		{name: "secret-looking file variable becomes a placeholder",
			text: "@apiKey = k-1234567890\nGET https://x.example.com/a?q={{apiKey}}\n",
			want: []string{"q=${env:APIKEY}", "# env: APIKEY"}},
		{name: "secret-looking file variable kept with show-secrets",
			text: "@apiKey = k-1234567890\nGET https://x.example.com/a?q={{apiKey}}\n",
			o:    HTTPFileOptions{APIOptions: APIOptions{ShowSecrets: true}},
			want: []string{"q=k-1234567890"}},
		{name: "literal braces and placeholders in the file are escaped",
			text: "POST https://x.example.com/t\n\n{\"tpl\": \"${env:HOME}\"}\n",
			want: []string{`$${env:HOME}`}},
		{name: "external handler is reported",
			text: "GET https://x.example.com/a\n\n> ./check.js\n",
			want: []string{"# not imported: request 1: the response handler script ./check.js"}},
		{name: "pre-request script is reported",
			text: "< {%\n request.variables.set('a', 1)\n%}\nGET https://x.example.com/a\n",
			want: []string{"pre-request script"}},
		{name: "graphql body",
			text: "POST https://x.example.com/graphql\nX-Request-Type: GraphQL\n\nquery { me { id } }\n\n{\"a\": 1}\n",
			want: []string{`{"query":"query { me { id } }","variables":{"a":1}}`}},
		{name: "unknown env",
			text: "GET https://x.example.com/a\n", o: HTTPFileOptions{Env: "prod", EnvFile: "testdata/httpfile/http-client.env.json"},
			err: "no such environment (dev, staging)"},
		{name: "empty file", text: "# nothing\n", err: "no requests found"},
		{name: "handler sets a value from a header",
			text: "POST https://x.example.com/login\n\n> {% client.global.set(\"sid\", response.headers.valueOf(\"X-Session\")) %}\n\n###\nGET https://x.example.com/me\nX-Session: {{sid}}\n",
			want: []string{"sid: header:X-Session", "X-Session: '{{.Vars.sid}}'"}},
		{name: "value used before the request that sets it",
			text: "GET https://x.example.com/me?t={{tok}}\n\n###\nPOST https://x.example.com/login\n\n> {% client.global.set(\"tok\", response.body.t) %}\n",
			want: []string{"skipped request 1: {{tok}} is set by a later request"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "x.http")
			if err := os.WriteFile(p, []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}
			tc.o.Path = p
			res, err := ImportHTTPFile([]byte(tc.text), tc.o)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := string(renderAPI(t, res))
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
		})
	}
}

func TestStripJSONC(t *testing.T) {
	in := `{
  // comment
  "a": "x // not a comment", /* block */
  "b": [1, 2,],
}`
	got := string(stripJSONC([]byte(in)))
	if strings.Contains(got, "comment\n") || strings.Contains(got, "block") || strings.Contains(got, ",]") {
		t.Fatalf("got %s", got)
	}
	if !strings.Contains(got, `"x // not a comment"`) {
		t.Fatalf("string changed: %s", got)
	}
}

func TestJSONPathSpec(t *testing.T) {
	for in, want := range map[string]string{
		"$.data.token": "data.token", ".items[0].id": "items.0.id", `["a"].b`: "a.b",
		"token": "token", "$": "", ".items[*]": "", ".a.b()": "",
	} {
		if got := jsonPathSpec(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
