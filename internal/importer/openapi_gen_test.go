package importer

import (
	"encoding/xml"
	"errors"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestGeneratedValuesAreValid(t *testing.T) {
	spec := []byte(`openapi: 3.0.0
servers: [{url: https://x.example.com}]
paths:
  /a/{id}/{day}:
    get:
      parameters:
        - {name: id, in: path, required: true, schema: {type: string, format: uuid}}
        - {name: day, in: path, required: true, schema: {type: string, format: date}}
        - {name: at, in: query, required: true, schema: {type: string, format: date-time}}
        - {name: mail, in: query, required: true, schema: {type: string, format: email}}
        - {name: ip, in: query, required: true, schema: {type: string, format: ipv6}}
        - {name: n, in: query, required: true, schema: {type: integer, minimum: 40, maximum: 42}}
        - {name: x, in: query, required: true, schema: {type: number, minimum: 1, exclusiveMinimum: true, maximum: 2, exclusiveMaximum: true}}
        - {name: s, in: query, required: true, schema: {type: string, minLength: 3, maxLength: 3}}
`)
	for seed := uint64(0); seed < 50; seed++ {
		cfg, _, _, err := ImportOpenAPI(spec, OpenAPIOptions{Seed: seed})
		if err != nil {
			t.Fatal(err)
		}
		st := cfg.Scenario.Steps[0]
		u := st.URL
		path, rawQuery, _ := strings.Cut(strings.TrimPrefix(u, "https://x.example.com/a/"), "?")
		parts := strings.Split(path, "/")
		if len(parts[0]) != 36 || parts[0][14] != '4' {
			t.Fatalf("uuid %q", parts[0])
		}
		if _, err := time.Parse(time.DateOnly, parts[1]); err != nil {
			t.Fatal(err)
		}
		q := map[string]string{}
		for _, kv := range strings.Split(rawQuery, "&") {
			k, v, _ := strings.Cut(kv, "=")
			v = strings.NewReplacer("%3A", ":", "%40", "@").Replace(v)
			q[k] = v
		}
		if _, err := time.Parse(time.RFC3339, q["at"]); err != nil {
			t.Fatal(err)
		}
		if _, err := mail.ParseAddress(q["mail"]); err != nil {
			t.Fatal(err)
		}
		if a, err := netip.ParseAddr(q["ip"]); err != nil || !a.Is6() {
			t.Fatalf("ipv6 %q %v", q["ip"], err)
		}
		if n := q["n"]; n != "40" && n != "41" && n != "42" {
			t.Fatalf("n=%s outside 40..42", n)
		}
		if x := q["x"]; x <= "1" || x >= "2" || strings.HasPrefix(x, "2") {
			t.Fatalf("x=%s outside (1,2)", x)
		}
		if len(q["s"]) != 3 {
			t.Fatalf("s=%q", q["s"])
		}
	}
}

func TestGenerationIsDeterministic(t *testing.T) {
	path := filepath.Join("testdata", "gen31.yaml")
	data := readFixture(t, "gen31.yaml")
	run := func(seed uint64) string {
		var notes []string
		cfg, env, skipped, err := ImportOpenAPI(data, OpenAPIOptions{Methods: []string{"GET", "POST"}, Seed: seed, Path: path, OnNote: func(n string) { notes = append(notes, n) }})
		if err != nil {
			t.Fatal(err)
		}
		if len(notes) != 1 || !strings.Contains(notes[0], "generated from the schema") {
			t.Fatalf("notes %q", notes)
		}
		return string(render(t, cfg, env, skipped))
	}
	if a, b := run(3), run(3); a != b {
		t.Fatal("the same seed gave different configs")
	}
	if run(3) == run(4) {
		t.Fatal("different seeds gave the same config")
	}
	_, _, skipped, err := ImportOpenAPI(data, OpenAPIOptions{Methods: []string{"GET", "POST"}, NoGenerate: true})
	if err == nil && len(skipped) == 0 {
		t.Fatal("--no-generate should skip operations without examples")
	}
}

func TestRemoteRefs(t *testing.T) {
	spec := []byte(`openapi: 3.0.0
servers: [{url: https://x.example.com}]
paths:
  /a:
    get:
      parameters:
        - $ref: 'https://specs.example.com/v1/common.yaml#/parameters/Q'
`)
	docs := map[string]string{
		"https://specs.example.com/v1/common.yaml":  "parameters:\n  Q: {name: q, in: query, required: true, schema: {$ref: 'types/q.yaml#/Q'}}\n",
		"https://specs.example.com/v1/types/q.yaml": "Q: {type: string, example: remote-ok}\n",
	}
	var fetched []string
	fetch := func(u string) ([]byte, error) {
		fetched = append(fetched, u)
		if d, ok := docs[u]; ok {
			return []byte(d), nil
		}
		return nil, errors.New("404")
	}
	if _, _, _, err := ImportOpenAPI(spec, OpenAPIOptions{Fetch: fetch}); err == nil || !strings.Contains(err.Error(), "--allow-remote-refs") {
		t.Fatalf("remote ref without the flag: %v", err)
	}
	if len(fetched) != 0 {
		t.Fatal("fetched without --allow-remote-refs")
	}
	cfg, _, _, err := ImportOpenAPI(spec, OpenAPIOptions{Fetch: fetch, AllowRemoteRefs: true})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Scenario.Steps[0].URL != "https://x.example.com/a?q=remote-ok" || len(fetched) != 2 {
		t.Fatalf("%s, fetched %v", cfg.Scenario.Steps[0].URL, fetched)
	}
}

func TestExternalRefCycleAndMissing(t *testing.T) {
	cfg, _, _, err := ImportOpenAPI(readFixture(t, "multi/openapi.yaml"), OpenAPIOptions{Methods: []string{"POST"}, Path: filepath.Join("testdata", "multi", "openapi.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Scenario.Steps) != 2 {
		t.Fatalf("%d steps", len(cfg.Scenario.Steps))
	}
	spec := []byte("openapi: 3.0.0\nservers: [{url: https://x.example.com}]\npaths: {/a: {get: {parameters: [{$ref: 'nope.yaml#/p'}]}}}")
	_, _, _, err = ImportOpenAPI(spec, OpenAPIOptions{Path: filepath.Join("testdata", "x.yaml")})
	if err == nil || !strings.Contains(err.Error(), "nope.yaml") {
		t.Fatalf("missing file: %v", err)
	}
	spec = []byte("openapi: 3.0.0\nservers: [{url: https://x.example.com}]\npaths: {/a: {get: {parameters: [{$ref: 'multi/common.yaml#/parameters/Missing'}]}}}")
	_, _, _, err = ImportOpenAPI(spec, OpenAPIOptions{Path: filepath.Join("testdata", "x.yaml")})
	if err == nil || !strings.Contains(err.Error(), `"Missing" not found`) {
		t.Fatalf("missing pointer: %v", err)
	}
}

func TestPatternValues(t *testing.T) {
	rng := newGen(&spec{root: &omap{m: map[string]any{}}}, 1).rng
	for _, p := range []string{
		`^[A-Z]{3}-\d{4}$`, `^\d{5}(-\d{4})?$`, `^(GET|POST|PUT)$`, `[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}`,
		`^[^/]+$`, `^\+?[1-9]\d{1,14}$`, `^#[0-9a-fA-F]{6}$`, `^v\d+\.\d+\.\d+$`, `^[a-z]+$`, `^\w{2,8}$`,
		`^\S+$`, `^.{3}$`,
	} {
		re := regexp.MustCompile(p)
		for range 20 {
			s, ok := fromPattern(rng, p, 0, -1)
			if !ok || !re.MatchString(s) {
				t.Fatalf("%s: %q %v", p, s, ok)
			}
		}
	}
	if s, ok := fromPattern(rng, `^[a-z]+$`, 6, 8); !ok || len(s) < 6 || len(s) > 8 {
		t.Fatalf("length bounds: %q", s)
	}
	for _, p := range []string{`^(?!admin).*$`, `(a)\1`} {
		if _, ok := fromPattern(rng, p, 0, -1); ok {
			t.Fatalf("%s should not be supported", p)
		}
	}
}

// TestPatternUniqueAndXMLBodies: pattern drives generated strings (and a
// pattern brench cannot read is said in a note), uniqueItems arrays hold
// distinct items, and an XML-only body is written as XML from its schema.
func TestPatternUniqueAndXMLBodies(t *testing.T) {
	spec := []byte(`openapi: 3.0.3
servers: [{url: https://x.example.com}]
paths:
  /codes/{code}:
    get:
      parameters:
        - {name: code, in: path, required: true, schema: {type: string, pattern: '^[A-Z]{2}-\d{3}$'}}
        - {name: who, in: query, required: true, schema: {type: string, pattern: '^(?!root)[a-z]+$'}}
        - {name: tags, in: query, required: true, explode: false, schema: {type: array, minItems: 3, uniqueItems: true, items: {type: string, enum: [a, b, c]}}}
        - {name: one, in: query, required: true, explode: false, schema: {type: array, minItems: 3, uniqueItems: true, items: {type: string, example: same}}}
  /pets:
    post:
      requestBody:
        required: true
        content:
          application/xml:
            schema: {$ref: '#/components/schemas/Pet'}
components:
  schemas:
    Pet:
      type: object
      xml: {name: pet}
      required: [id, name]
      properties:
        id: {type: integer, minimum: 7, maximum: 7, xml: {attribute: true}}
        name: {type: string, example: 'Rex & <Co>'}
        tags:
          type: array
          xml: {wrapped: true}
          items: {type: string, enum: [good], xml: {name: tag}}
        owner:
          $ref: '#/components/schemas/Owner'
    Owner:
      type: object
      xml: {prefix: o, namespace: 'https://example.com/o'}
      properties:
        email: {type: string, format: email, pattern: '^user\d+@example\.com$'}
`)
	for seed := uint64(0); seed < 20; seed++ {
		var notes []string
		cfg, _, skipped, err := ImportOpenAPI(spec, OpenAPIOptions{Methods: []string{"GET", "POST"}, Seed: seed, OnNote: func(n string) { notes = append(notes, n) }})
		if err != nil || len(skipped) != 0 {
			t.Fatal(err, skipped)
		}
		get, post := cfg.Scenario.Steps[0], cfg.Scenario.Steps[1]
		path, q, _ := strings.Cut(strings.TrimPrefix(get.URL, "https://x.example.com/codes/"), "?")
		if !regexp.MustCompile(`^[A-Z]{2}-\d{3}$`).MatchString(path) {
			t.Fatalf("code %q", path)
		}
		vals, _ := url.ParseQuery(q)
		tags := strings.Split(vals.Get("tags"), ",")
		if len(tags) != 3 || tags[0] == tags[1] || tags[1] == tags[2] || tags[0] == tags[2] {
			t.Fatalf("tags %v", tags)
		}
		if one := strings.Split(vals.Get("one"), ","); len(one) != 3 || one[0] != "same" || one[1] == "same" || one[1] == one[2] {
			t.Fatalf("unique items after the example: %v", one)
		}
		joined := strings.Join(notes, "\n")
		if !strings.Contains(joined, `pattern "^(?!root)[a-z]+$"`) {
			t.Fatalf("notes %v", notes)
		}
		if post.Headers["Content-Type"] != "application/xml" {
			t.Fatalf("content type %q", post.Headers["Content-Type"])
		}
		want := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<pet id="7"><name>Rex &amp; &lt;Co&gt;</name><tags><tag>good</tag></tags><o:owner xmlns:o="https://example.com/o"><email>`
		if !strings.HasPrefix(post.Body, want) || !strings.HasSuffix(post.Body, "</email></o:owner></pet>\n") {
			t.Fatalf("xml body:\n%s", post.Body)
		}
		var doc struct {
			XMLName xml.Name
			ID      string `xml:"id,attr"`
		}
		if err := xml.Unmarshal([]byte(post.Body), &doc); err != nil || doc.XMLName.Local != "pet" || doc.ID != "7" {
			t.Fatalf("parse: %v %+v", err, doc)
		}
		email := post.Body[strings.Index(post.Body, "<email>")+7 : strings.Index(post.Body, "</email>")]
		if !regexp.MustCompile(`^user\d+@example\.com$`).MatchString(email) {
			t.Fatalf("email %q", email)
		}
	}
}

// TestGenDiscriminatorAndReadOnly: a generated body names its type in the
// discriminator property (the mapping key, else the schema name), and
// leaves out readOnly properties even when they are required (that
// applies to responses). Before, petType was a random word the server
// would refuse and the readOnly id was sent.
func TestGenDiscriminatorAndReadOnly(t *testing.T) {
	data, err := os.ReadFile("testdata/discriminator.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, skipped, err := ImportOpenAPI(data, OpenAPIOptions{Methods: []string{"POST"}})
	if err != nil || len(skipped) != 0 {
		t.Fatal(err, skipped)
	}
	want := map[string]string{"/pets": `"petType":"Cat"`, "/pets3": `"petType":"kitty"`}
	for _, st := range cfg.Scenario.Steps {
		if strings.Contains(st.Body, `"id"`) || strings.Contains(st.Body, "createdAt") {
			t.Errorf("%s sends a readOnly property: %s", st.URL, st.Body)
		}
		for path, w := range want {
			if strings.HasSuffix(st.URL, path) && !strings.Contains(st.Body, w) {
				t.Errorf("%s body %s, want %s", path, st.Body, w)
			}
		}
	}
}
