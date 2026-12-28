package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// schemaCheck is a small JSON Schema evaluator for the keywords
// ConfigSchema uses (type, properties, additionalProperties,
// patternProperties, propertyNames, items, enum, pattern). It returns the first problem.
func schemaCheck(s map[string]any, v any, at string) error {
	if t, ok := s["type"]; ok && !typeMatches(t, v) {
		return fmt.Errorf("%s: %T does not match type %v", at, v, t)
	}
	if e, ok := s["enum"].([]any); ok {
		found := false
		for _, x := range e {
			found = found || fmt.Sprint(x) == fmt.Sprint(v)
		}
		if !found {
			return fmt.Errorf("%s: %v is not one of %v", at, v, e)
		}
	}
	if p, ok := s["pattern"].(string); ok {
		if str, ok := v.(string); ok && !regexp.MustCompile(p).MatchString(str) {
			return fmt.Errorf("%s: %q does not match %s", at, str, p)
		}
	}
	switch v := v.(type) {
	case map[string]any:
		props, _ := s["properties"].(map[string]any)
		pats, _ := s["patternProperties"].(map[string]any)
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if pn, ok := s["propertyNames"].(map[string]any); ok {
			for _, k := range keys {
				if err := schemaCheck(pn, k, at+" key "+k); err != nil {
					return err
				}
			}
		}
		for _, k := range keys {
			if ps, ok := props[k].(map[string]any); ok {
				if err := schemaCheck(ps, v[k], at+"."+k); err != nil {
					return err
				}
				continue
			}
			matched := false
			for p, ps := range pats {
				if regexp.MustCompile(p).MatchString(k) {
					matched = true
					if err := schemaCheck(ps.(map[string]any), v[k], at+"."+k); err != nil {
						return err
					}
				}
			}
			if matched {
				continue
			}
			switch ap := s["additionalProperties"].(type) {
			case bool:
				if !ap {
					return fmt.Errorf("%s: unknown key %q", at, k)
				}
			case map[string]any:
				if err := schemaCheck(ap, v[k], at+"."+k); err != nil {
					return err
				}
			}
		}
	case []any:
		if is, ok := s["items"].(map[string]any); ok {
			for i, x := range v {
				if err := schemaCheck(is, x, fmt.Sprintf("%s[%d]", at, i)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func typeMatches(t any, v any) bool {
	if l, ok := t.([]any); ok {
		for _, x := range l {
			if typeMatches(x, v) {
				return true
			}
		}
		return false
	}
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	case "number":
		_, ok := v.(float64)
		return ok
	}
	return true
}

// toJSONValue turns a decoded YAML value into what encoding/json would give.
func toJSONValue(t *testing.T, data []byte, isJSON bool) any {
	t.Helper()
	var v any
	if isJSON {
		if err := json.Unmarshal(data, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if err := yaml.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(normYAML(v))
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func normYAML(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = normYAML(x)
		}
		return v
	case map[any]any:
		m := map[string]any{}
		for k, x := range v {
			m[fmt.Sprint(k)] = normYAML(x)
		}
		return m
	case []any:
		for i, x := range v {
			v[i] = normYAML(x)
		}
	}
	return v
}

func loadSchema(t *testing.T) map[string]any {
	t.Helper()
	var s map[string]any
	if err := json.Unmarshal(ConfigSchema(), &s); err != nil {
		t.Fatalf("the schema is not JSON: %v", err)
	}
	return s
}

// Every example and every config brench writes is valid under the schema,
// and the schema catches what brench run -f refuses.
func TestSchemaAcceptsExamples(t *testing.T) {
	s := loadSchema(t)
	files, _ := filepath.Glob(filepath.Join("..", "..", "examples", "*.yaml"))
	more, _ := filepath.Glob(filepath.Join("..", "..", "examples", "*.json"))
	files = append(files, more...)
	if len(files) < 10 {
		t.Fatalf("found %d examples", len(files))
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := schemaCheck(s, toJSONValue(t, data, strings.HasSuffix(f, ".json")), filepath.Base(f)); err != nil {
			t.Errorf("schema refuses an example: %v", err)
		}
	}
	doc := "$schema: " + SchemaURL + "\nbaseUrl: https://a.example\nvars: {a: b}\nduration: 1m30s\ntimeout: 5\nallowPrivate: true\n" +
		"environments:\n  local:\n    baseUrl: http://127.0.0.1:8080\n    duration: 10s\n    headers: {X: y}\n" +
		"assertions: {requireStatus: {200: true}}\nscenario:\n  mode: sequence\n  steps:\n    - url: /a\n      check: [{status: 2xx}]\n"
	if err := schemaCheck(s, toJSONValue(t, []byte(doc), false), "doc"); err != nil {
		t.Fatalf("schema refuses the file-only keys: %v", err)
	}
	if _, err := loadText(t, doc, loadOptions{}); err != nil {
		t.Fatalf("brench refuses what the schema takes: %v", err)
	}
}

func TestSchemaRefusesWhatBrenchRefuses(t *testing.T) {
	s := loadSchema(t)
	for _, doc := range []string{
		"worker: 3\n",
		"scenario: {mode: random}\n",
		"executor: open\n",
		"environments:\n  a: {workerz: 1}\n",
		"environments:\n  a:\n    environments: {}\n",
		"duration: soon\n",
		"workers: ten\n",
		"workers: 1.5\n",
		"tls: {minVersion: \"1.4\"}\n",
	} {
		if err := schemaCheck(s, toJSONValue(t, []byte(doc), false), "doc"); err == nil {
			t.Errorf("schema takes %q", doc)
		}
	}
}

func TestSchemaHasDescriptions(t *testing.T) {
	s := loadSchema(t)
	props := s["properties"].(map[string]any)
	for _, k := range []string{"url", "baseUrl", "vars", "environments", "duration", "workers", "requestsPerSecond", "scenario", "check", "slo"} {
		p, ok := props[k].(map[string]any)
		if !ok || p["description"] == nil {
			t.Errorf("%s has no description", k)
		}
	}
	env := props["environments"].(map[string]any)["additionalProperties"].(map[string]any)["properties"].(map[string]any)
	if _, ok := env["environments"]; ok {
		t.Error("an environment may not nest environments")
	}
	if env["baseUrl"].(map[string]any)["description"] == nil {
		t.Error("environment keys have no descriptions")
	}
}

func TestSchemaCommand(t *testing.T) {
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"schema"}); code != ExitOK || out.String() != string(ConfigSchema()) {
		t.Fatalf("exit %d", code)
	}
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"schema", "x"}); code != ExitUsage || !strings.Contains(errb.String(), "no arguments") {
		t.Fatalf("exit %d %s", code, errb)
	}
}

func TestGeneratedConfigsStartWithSchemaLine(t *testing.T) {
	dir := t.TempDir()
	har := filepath.Join(dir, "a.har")
	if err := os.WriteFile(har, []byte(`{"log":{"entries":[{"request":{"method":"GET","url":"https://api.example.com/a","headers":[]},"response":{"status":200}}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"import", "har", har}); code != ExitOK {
		t.Fatalf("import: %d %s", code, errb)
	}
	if !strings.HasPrefix(out.String(), schemaModeline) {
		t.Fatalf("import output starts %q", out.String()[:min(80, out.Len())])
	}
	if err := schemaCheck(loadSchema(t), toJSONValue(t, out.Bytes(), false), "import"); err != nil {
		t.Fatalf("schema refuses the imported config: %v", err)
	}
}

// What brench refuses for a fraction the schema refuses too, and both take
// a fraction of a second.
func TestSchemaAndLoaderAgreeOnNumbers(t *testing.T) {
	s := loadSchema(t)
	for doc, ok := range map[string]bool{
		"url: https://a.example/\nworkers: 1.5\n":           false,
		"url: https://a.example/\nrequestsPerSecond: 2.5\n": false,
		"url: https://a.example/\nduration: 1.5\n":          true,
		"url: https://a.example/\nvars: {a-b: x}\n":         false,
		"url: https://a.example/\nvars: {a_b: x}\n":         true,
		"url: https://a.example/\ntimeout: 2\n":             true,
	} {
		_, lerr := loadText(t, doc, loadOptions{})
		serr := schemaCheck(s, toJSONValue(t, []byte(doc), false), "doc")
		if (lerr == nil) != ok || (serr == nil) != ok {
			t.Errorf("%q: loader %v, schema %v, want ok=%v", doc, lerr, serr, ok)
		}
	}
}
