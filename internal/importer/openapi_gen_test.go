package importer

import (
	"errors"
	"net/mail"
	"net/netip"
	"path/filepath"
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
