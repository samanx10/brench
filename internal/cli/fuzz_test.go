package cli

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	share "github.com/samanx10/brench/internal/render"
)

// wellFormedXML reports whether s parses as XML from start to end, which is
// what an SVG viewer needs. User strings (URLs, labels, model names) are
// interpolated into the SVGs, so this checks they are escaped.
func wellFormedXML(s string) error {
	d := xml.NewDecoder(bytes.NewReader([]byte(s)))
	for {
		_, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// FuzzReportDecode: `brench report` auto-detects run, comparison and LLM JSON
// and renders every output. Whatever it accepts must render without panicking,
// produce well-formed SVG, and re-detect as the same kind after re-encoding.
func FuzzReportDecode(f *testing.F) {
	for _, name := range []string{"run-closed.json", "run-constant.json", "vs-node-rust.json", "vs-no-difference.json", "llm-ollama.json"} {
		if b, err := os.ReadFile(filepath.Join("..", "render", "testdata", name)); err == nil {
			f.Add(b)
		}
	}
	f.Add([]byte(`{"result":{"test":{"id":"x","config":{"url":"http://a/<&>\"'"}}}}`))
	f.Add([]byte(`{"a":{"label":"<A>"},"b":{"label":"]]>"},"metrics":[{"name":"p99","ratio":-1}]}`))
	f.Add([]byte(`{"levels":[{"concurrency":0}],"config":{"model":"m&<"}}`))
	f.Add([]byte(`{"latency":{"p99":1e308,"max":-5},"rps":1e308}`))
	f.Add([]byte(`{"runs":[]}`))
	f.Add([]byte(`{"result":{"result":{"result":{}}}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := share.Decode(data)
		if err != nil {
			return
		}
		d = redactDoc(d)
		for _, theme := range []string{"dark", "light"} {
			o := share.Options{Theme: theme}
			for name, svg := range map[string]string{"poster": poster(d, o), "og": ogCard(d, o)} {
				if err := wellFormedXML(svg); err != nil {
					t.Fatalf("%s %s SVG is not well-formed XML: %v", d.Kind, name, err)
				}
			}
		}
		if err := wellFormedXML(badge(d)); err != nil {
			t.Fatalf("%s badge is not well-formed XML: %v", d.Kind, err)
		}
		if err := writeHTML(io.Discard, d); err != nil {
			t.Fatalf("html: %v", err)
		}
		if err := writeMarkdownDoc(io.Discard, d); err != nil {
			t.Fatalf("markdown: %v", err)
		}
		var js bytes.Buffer
		if err := writeJSONDoc(&js, d); err != nil {
			// NaN/Inf cannot come out of JSON decoding, so encoding must work.
			t.Fatalf("json: %v", err)
		}
		d2, err := share.Decode(js.Bytes())
		if err != nil {
			t.Fatalf("re-encoded %s no longer decodes: %v\n%s", d.Kind, err, js.Bytes())
		}
		if d2.Kind != d.Kind {
			t.Fatalf("kind changed after round trip: %s -> %s", d.Kind, d2.Kind)
		}
	})
}

// FuzzLoadConfigFile parses arbitrary JSON and YAML config files. An accepted
// config must survive a JSON round trip unchanged, since `run --json` writes
// the config back out and `brench run --config` must read it again.
func FuzzLoadConfigFile(f *testing.F) {
	for _, name := range []string{"simple.json", "simple.yaml", "auth.yaml", "constant-rate.yaml", "scenario.yaml", "sequence-scenario.yaml"} {
		if b, err := os.ReadFile(filepath.Join("..", "..", "examples", name)); err == nil {
			f.Add(b, filepath.Ext(name) == ".json")
		}
	}
	f.Add([]byte("url: http://x\nworkers: 1e9\n"), false)
	f.Add([]byte("url: &a http://x\nmethod: *a\n"), false)
	f.Add([]byte("---\n---\n"), false)
	f.Add([]byte(`{"url":"http://x","worker":10}`), true)
	f.Add([]byte(`{"url":"http://x"}{"url":"http://y"}`), true)
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, data []byte, isJSON bool) {
		path := filepath.Join(dir, "c.yaml")
		if isJSON {
			path = filepath.Join(dir, "c.json")
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfigFile(path)
		if err != nil {
			if err.Error() == "" {
				t.Fatal("empty error message")
			}
			return
		}
		b1, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("accepted config does not encode: %v", err)
		}
		jpath := filepath.Join(dir, "round.json")
		if err := os.WriteFile(jpath, b1, 0o600); err != nil {
			t.Fatal(err)
		}
		cfg2, err := LoadConfigFile(jpath)
		if err != nil {
			t.Fatalf("config written by brench does not load again: %v\n%s", err, b1)
		}
		b2, _ := json.Marshal(cfg2)
		if !bytes.Equal(b1, b2) {
			t.Fatalf("config changed in a round trip:\n%s\n%s", b1, b2)
		}
	})
}
