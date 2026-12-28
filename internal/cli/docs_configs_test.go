package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// configKeys are top-level keys only a brench config has; a YAML or JSON
// document with one of them (and none of otherKeys) is taken as a config.
var configKeys = []string{"url", "scenario", "benchmarks", "baseUrl", "protocol", "requestsPerSecond", "environments"}

// otherKeys mark documents that are not brench configs (CI workflows,
// compose files, Grafana provisioning, MCP client configs, ...).
var otherKeys = []string{"jobs", "on", "services", "apiVersion", "datasources", "providers", "mcpServers", "image", "script", "steps", "version", "orbs", "workflows", "pipeline", "include"}

type configSample struct {
	at     string // file:line for messages
	data   []byte
	isJSON bool
}

// docConfigs collects every brench config in examples/ and every complete
// config shown in a ```yaml or ```json block of the docs and README.
func docConfigs(t *testing.T) []configSample {
	t.Helper()
	root := filepath.Join("..", "..")
	var out []configSample
	_ = filepath.WalkDir(filepath.Join(root, "examples"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext != ".yaml" && ext != ".yml" && ext != ".json" {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, configSample{at: filepath.ToSlash(rel), data: data, isJSON: ext == ".json"})
		return nil
	})
	var docs []string
	for _, g := range []string{"README.md", "docs/*.md", "docs/guide/*.md"} {
		m, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(g)))
		docs = append(docs, m...)
	}
	fence := regexp.MustCompile("(?m)^```(yaml|yml|json)[ \t]*\r?\n")
	for _, p := range docs {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		text := string(data)
		for _, m := range fence.FindAllStringSubmatchIndex(text, -1) {
			start := m[1]
			end := strings.Index(text[start:], "\n```")
			if end < 0 {
				continue
			}
			block := text[start : start+end+1]
			line := strings.Count(text[:start], "\n") + 1
			out = append(out, configSample{at: filepath.ToSlash(rel) + ":" + strconv.Itoa(line), data: []byte(block), isJSON: text[m[2]:m[3]] == "json"})
		}
	}
	return out
}

var topKeyRE = regexp.MustCompile(`(?m)^"?([A-Za-z]+)"?:`)

// isConfig says whether a document is a whole brench config.
func isConfig(data []byte, isJSON bool) bool {
	var top map[string]any
	var err error
	if isJSON {
		err = json.Unmarshal(data, &top)
	} else {
		err = yaml.Unmarshal(data, &top)
	}
	if err != nil {
		// Not valid at all: a config if it has a config key at the top
		// (the loader then says what is wrong).
		top = map[string]any{}
		for _, m := range topKeyRE.FindAllSubmatch(data, -1) {
			top[string(m[1])] = true
		}
	}
	has := func(keys []string) bool {
		for _, k := range keys {
			if _, ok := top[k]; ok {
				return true
			}
		}
		return false
	}
	return has(configKeys) && !has(otherKeys)
}

// TestDocsConfigsLoadAndMatchSchema: every config in examples/ and the docs
// loads in brench (strict keys, environments, benchmarks, vars, baseUrl,
// durations) and is valid under schema/brench.schema.json, so the docs, the
// schema and the loader agree.
func TestDocsConfigsLoadAndMatchSchema(t *testing.T) {
	s := loadSchema(t)
	stand := func(string) string { return "http://stand-in.example" }
	n := 0
	for _, c := range docConfigs(t) {
		if !isConfig(c.data, c.isJSON) {
			continue
		}
		n++
		if err := loadAll(c, stand); err != nil {
			t.Errorf("%s: brench refuses it: %v", c.at, err)
			continue
		}
		if err := schemaCheck(s, toJSONValue(t, c.data, c.isJSON), c.at); err != nil {
			t.Errorf("%s: the schema refuses it: %v", c.at, err)
		}
	}
	t.Logf("%d configs checked", n)
	if n < 40 {
		t.Fatalf("found only %d configs in examples/ and the docs: is the detection broken?", n)
	}
}

// loadAll loads a config as brench run -f would, at the top level and in
// every environment (each benchmark of a project file too).
func loadAll(c configSample, getenv func(string) string) error {
	doc, err := decodeDoc(c.at, c.data, c.isJSON)
	if err != nil {
		return err
	}
	if len(doc.Benchmarks) > 0 {
		p, err := readProjectData(c.at, c.data)
		if err != nil {
			return err
		}
		for _, b := range p.names {
			envs := append([]string{""}, doc.envNames()...)
			for n := range doc.Benchmarks[b].Environments {
				envs = append(envs, n)
			}
			for _, e := range envs {
				if _, err := p.config(b, loadOptions{env: e, getenv: getenv}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, e := range append([]string{""}, doc.envNames()...) {
		if _, err := loadConfigData(c.at, c.data, c.isJSON, ".", loadOptions{env: e, getenv: getenv}); err != nil {
			return err
		}
	}
	return nil
}
