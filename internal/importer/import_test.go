package importer

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// render is what a golden file holds: the config YAML, then the variables
// to set and the skipped entries as comments.
func render(t *testing.T, cfg models.TestConfig, env []string, skipped []Skipped) []byte {
	t.Helper()
	out, err := YAML(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	b.Write(out)
	fmt.Fprintf(&b, "# env: %s\n", strings.Join(env, ", "))
	for _, s := range skipped {
		fmt.Fprintf(&b, "# skipped %s: %s\n", s.What, s.Why)
	}
	return b.Bytes()
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/importer -update to create it)", err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs from the golden file (go test ./internal/importer -update rewrites it)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestImportHARGolden(t *testing.T) {
	cases := []struct {
		golden string
		opt    HAROptions
	}{
		{"session.sequence.golden.yaml", HAROptions{}},
		{"session.weighted.golden.yaml", HAROptions{Weighted: true, IncludeHosts: []string{"example.com"}}},
		{"session.api-only.golden.yaml", HAROptions{IncludeHosts: []string{"api.example.com"}, NoThinkTime: true}},
	}
	for _, tc := range cases {
		t.Run(tc.golden, func(t *testing.T) {
			cfg, skipped, err := ImportHAR(readFixture(t, "session.har"), tc.opt)
			if err != nil {
				t.Fatal(err)
			}
			env := Secrets(&cfg, true)
			golden(t, tc.golden, render(t, cfg, env, skipped))
		})
	}
}

func TestImportHARBehaviour(t *testing.T) {
	data := readFixture(t, "session.har")
	cfg, _, err := ImportHAR(data, HAROptions{})
	if err != nil {
		t.Fatal(err)
	}
	steps := cfg.Scenario.Steps
	if cfg.Scenario.Mode != models.ScenarioSequence {
		t.Fatalf("mode %q", cfg.Scenario.Mode)
	}
	for _, st := range steps {
		if strings.Contains(st.URL, "/static/") || strings.HasSuffix(st.URL, ".png") || strings.HasPrefix(st.URL, "data:") {
			t.Fatalf("static or data URL kept: %s", st.URL)
		}
		if st.Method == "OPTIONS" {
			t.Fatal("CORS preflight kept")
		}
		for k := range st.Headers {
			if strings.HasPrefix(k, ":") || strings.HasPrefix(strings.ToLower(k), "sec-fetch") || strings.EqualFold(k, "content-length") {
				t.Fatalf("header %s kept", k)
			}
		}
	}
	sessions := 0
	for _, st := range steps {
		if strings.HasSuffix(st.URL, "/v1/session") {
			sessions++
		}
	}
	if sessions != 1 {
		t.Fatalf("duplicate request kept %d times, want 1", sessions)
	}
	// session started at .400, took 50 ms; the next kept request (cart POST) starts at 1.500.
	if steps[1].ThinkTimeMs != 1050 {
		t.Fatalf("think time after the session call = %d, want 1050", steps[1].ThinkTimeMs)
	}
	if last := steps[len(steps)-2]; last.ThinkTimeMs != 60_000 {
		t.Fatalf("a long pause is capped at 60000 ms, got %d", last.ThinkTimeMs)
	}

	all, _, _ := ImportHAR(data, HAROptions{NoDedupe: true, KeepStatic: true})
	if len(all.Scenario.Steps) <= len(steps) {
		t.Fatalf("--no-dedupe --keep-static should keep more steps: %d vs %d", len(all.Scenario.Steps), len(steps))
	}
	w, _, _ := ImportHAR(data, HAROptions{Weighted: true})
	for _, st := range w.Scenario.Steps {
		if strings.HasSuffix(st.URL, "/v1/session") && st.Weight != 2 {
			t.Fatalf("weighted: a request seen twice gets weight 2, got %d", st.Weight)
		}
	}
	if _, _, err := ImportHAR(data, HAROptions{IncludeHosts: []string{"nothing.invalid"}}); err == nil {
		t.Fatal("no steps left should be an error")
	}
	if _, _, err := ImportHAR([]byte("not json"), HAROptions{}); err == nil || !strings.Contains(err.Error(), "HAR") {
		t.Fatalf("bad file: %v", err)
	}
	few, skipped, _ := ImportHAR(data, HAROptions{MaxSteps: 2})
	if len(few.Scenario.Steps) != 2 || !strings.Contains(fmt.Sprint(skipped), "2-step scenario limit") {
		t.Fatalf("MaxSteps: %d steps, skipped %v", len(few.Scenario.Steps), skipped)
	}
}

func TestSecretsNeverLeak(t *testing.T) {
	cfg, _, err := ImportHAR(readFixture(t, "session.har"), HAROptions{})
	if err != nil {
		t.Fatal(err)
	}
	Secrets(&cfg, true)
	out, _ := YAML(cfg, "")
	for _, secret := range []string{"fake-token-123", "fake-session", "fake-cart-token", "fake-pass", "fake-key-789"} {
		if bytes.Contains(out, []byte(secret)) {
			t.Fatalf("secret %q in the imported config:\n%s", secret, out)
		}
	}
	kept, _, _ := ImportHAR(readFixture(t, "session.har"), HAROptions{})
	Secrets(&kept, false)
	out, _ = YAML(kept, "")
	if !bytes.Contains(out, []byte("fake-token-123")) {
		t.Fatal("--show-secrets should keep the values")
	}
}

func TestSecretsPlaceholders(t *testing.T) {
	cfg := models.TestConfig{
		URL:     "https://x.example.com/a?q=1&access_token=abc&author=me#frag",
		Headers: map[string]string{"Authorization": "Basic dXNlcjpwYXNz", "X-Api-Key": "k1", "Accept": "a/b"},
		Body:    `{"user":{"name":"ann","password":"p@ss"},"keyword":"go","note":"${env:LITERAL}"}`,
	}
	env := Secrets(&cfg, true)
	if got, want := strings.Join(env, ","), "ACCESS_TOKEN,BASIC_AUTH,PASSWORD,X_API_KEY"; got != want {
		t.Fatalf("env = %s, want %s", got, want)
	}
	if cfg.URL != "https://x.example.com/a?q=1&access_token=${env:ACCESS_TOKEN}&author=me#frag" {
		t.Fatalf("url = %s", cfg.URL)
	}
	if cfg.Headers["Authorization"] != "Basic ${env:BASIC_AUTH}" || cfg.Headers["X-Api-Key"] != "${env:X_API_KEY}" || cfg.Headers["Accept"] != "a/b" {
		t.Fatalf("headers = %v", cfg.Headers)
	}
	if cfg.Body != `{"user":{"name":"ann","password":"${env:PASSWORD}"},"keyword":"go","note":"$${env:LITERAL}"}` {
		t.Fatalf("body = %s", cfg.Body)
	}
}

func TestImportOpenAPIGolden(t *testing.T) {
	cases := []struct {
		golden, spec string
		opt          OpenAPIOptions
	}{
		{"petstore.get.golden.yaml", "petstore.yaml", OpenAPIOptions{NoGenerate: true}},
		{"petstore.all.golden.yaml", "petstore.yaml", OpenAPIOptions{
			Methods: []string{"GET", "POST", "PUT", "DELETE"}, BaseURL: "https://api.example.com/",
			Params: map[string]string{"q": "cat food", "limit": "5"}, NoGenerate: true,
		}},
		{"petstore.generated.golden.yaml", "petstore.yaml", OpenAPIOptions{
			Methods: []string{"GET", "POST", "PUT", "DELETE"}, BaseURL: "https://api.example.com/", Seed: 7,
		}},
		{"inventory.golden.yaml", "inventory.json", OpenAPIOptions{Methods: []string{"GET", "PATCH"}, BaseURL: "https://inv.example.com", NoGenerate: true}},
		{"multi.golden.yaml", "multi/openapi.yaml", OpenAPIOptions{Methods: []string{"GET", "POST"}, Seed: 1}},
		{"gen31.golden.yaml", "gen31.yaml", OpenAPIOptions{Methods: []string{"GET", "POST"}, Seed: 1}},
		{"swagger2.golden.yaml", "swagger2.yaml", OpenAPIOptions{Methods: []string{"GET", "POST"}, Seed: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.golden, func(t *testing.T) {
			tc.opt.Path = filepath.Join("testdata", filepath.FromSlash(tc.spec))
			cfg, env, skipped, err := ImportOpenAPI(readFixture(t, tc.spec), tc.opt)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, tc.golden, render(t, cfg, env, skipped))
		})
	}
}

func TestImportOpenAPIErrors(t *testing.T) {
	cases := []struct {
		spec string
		opt  OpenAPIOptions
		want string
	}{
		{`swagger: "1.2"`, OpenAPIOptions{}, "Swagger 2.0 and OpenAPI 3.0/3.1"},
		{"swagger: \"2.0\"\npaths: {/a: {get: {}}}", OpenAPIOptions{}, "--base-url"},
		{"openapi: 3.0.0\nservers: [{url: https://x.example.com}]\npaths: {/a: {get: {parameters: [{$ref: 'other.yaml#/p'}]}}}", OpenAPIOptions{}, "not read from a file"},
		{"openapi: 3.0.0\nservers: [{url: https://x.example.com}]\npaths: {/a: {get: {parameters: [{$ref: 'https://specs.example.com/p.yaml#/p'}]}}}", OpenAPIOptions{}, "--allow-remote-refs"},
		{`openapi: 3.0.0`, OpenAPIOptions{BaseURL: "https://x.example.com"}, "no paths"},
		{"openapi: 3.0.0\npaths: {/a: {get: {}}}", OpenAPIOptions{}, "--base-url"},
		{"openapi: 3.0.0\nservers: [{url: /v1}]\npaths: {/a: {get: {}}}", OpenAPIOptions{}, "--base-url https://your-host/v1"},
		{"openapi: 3.0.0\npaths:\n  /a/{id}:\n    get: {}", OpenAPIOptions{BaseURL: "https://x.example.com"}, "--param id=VALUE"},
		{"openapi: 3.0.0\npaths: {/a: {get: {}}}", OpenAPIOptions{BaseURL: "x.example.com"}, "needs a scheme"},
		{"[1, 2", OpenAPIOptions{}, "not valid YAML or JSON"},
	}
	for _, tc := range cases {
		_, _, _, err := ImportOpenAPI([]byte(tc.spec), tc.opt)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: err = %v, want %q", tc.spec, err, tc.want)
		}
	}
}

// TestHARMultipartParams: a multipart post exported as params only (no
// text) is written as multipart again, with a boundary that matches its
// Content-Type, not as a urlencoded body under a multipart header.
func TestHARMultipartParams(t *testing.T) {
	har := []byte(`{"log":{"entries":[{"startedDateTime":"2026-12-25T10:00:00.000Z","time":5,
	  "request":{"method":"POST","url":"https://app.example.com/upload",
	    "headers":[{"name":"Content-Type","value":"multipart/form-data; boundary=----WebKitFormBoundaryOLD"}],
	    "postData":{"mimeType":"multipart/form-data; boundary=----WebKitFormBoundaryOLD",
	      "params":[{"name":"title","value":"hello"},{"name":"doc","fileName":"a.txt","contentType":"text/plain"}]}},
	  "response":{"status":200,"headers":[],"content":{"mimeType":"application/json","text":"{}"}}}]}}`)
	res, err := ImportHARWith(har, HAROptions{})
	if err != nil {
		t.Fatal(err)
	}
	st := res.Config.Scenario.Steps[0]
	ct := st.Headers["Content-Type"]
	_, params, err := mime.ParseMediaType(ct)
	if err != nil || strings.Contains(ct, "OLD") || len(st.Headers) != 1 {
		t.Fatalf("content type %q (%v), headers %v", ct, err, st.Headers)
	}
	r := multipart.NewReader(strings.NewReader(st.Body), params["boundary"])
	var names []string
	for {
		p, err := r.NextPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(p)
		names = append(names, p.FormName()+"="+string(b)+";"+p.FileName())
	}
	if strings.Join(names, " ") != "title=hello; doc=;a.txt" {
		t.Fatalf("parts %v\n%s", names, st.Body)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "file parts are sent empty") {
		t.Fatalf("notes %v", res.Notes)
	}
}

// A URL's user:password@ (or a token as the user) and signature headers
// were written into imported configs as recorded; brench's reports hide
// both, and so must an import.
func TestSecretsURLUserinfoAndSignature(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://ann:pw1@x.example.com/a?q=1", "https://ann:${env:URL_PASSWORD}@x.example.com/a?q=1"},
		{"https://tok1@x.example.com/", "https://${env:URL_USERINFO}@x.example.com/"},
		{"https://x.example.com/a@b?c=d@e", "https://x.example.com/a@b?c=d@e"},
		{"https://ann:@x.example.com/", "https://ann:@x.example.com/"},
	} {
		cfg := models.TestConfig{URL: tc.in, Scenario: &models.Scenario{Steps: []models.Step{{URL: tc.in}}}}
		Secrets(&cfg, true)
		if cfg.URL != tc.want || cfg.Scenario.Steps[0].URL != tc.want {
			t.Errorf("%s -> %s / %s, want %s", tc.in, cfg.URL, cfg.Scenario.Steps[0].URL, tc.want)
		}
	}
	cfg := models.TestConfig{URL: "https://x.example.com/", Headers: map[string]string{"X-Hub-Signature-256": "sha256=s1"}}
	if env := Secrets(&cfg, true); strings.Join(env, ",") != "X_HUB_SIGNATURE_256" || cfg.Headers["X-Hub-Signature-256"] != "${env:X_HUB_SIGNATURE_256}" {
		t.Errorf("signature header: %v %v", env, cfg.Headers)
	}
}
