package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/models"

	"gopkg.in/yaml.v3"
)

// LoadConfigFile reads a run config (models.TestConfig) from a .json file or a
// YAML file (any other extension). Unknown fields are an error, so a typo such
// as "worker: 10" is reported instead of silently ignored. Errors name the
// file, the line where the format gives one, and the field the user probably
// meant.
func LoadConfigFile(path string) (models.TestConfig, error) {
	return LoadConfigFileEnv(path, os.Getenv)
}

// LoadConfigFileEnv is LoadConfigFile with ${env:NAME} placeholders in url,
// headers and body (top level and every scenario step) filled in from
// getenv. A placeholder whose variable is unset or empty is an error, so a
// missing secret fails before any load is sent. $${env:NAME} is written out
// as the literal text ${env:NAME}.
func LoadConfigFileEnv(path string, getenv func(string) string) (models.TestConfig, error) {
	cfg, err := decodeConfigFile(path)
	if err != nil {
		return cfg, err
	}
	if err := expandConfigEnv(&cfg, getenv); err != nil {
		return cfg, fmt.Errorf("config file %s: %w", path, err)
	}
	return cfg, nil
}

// expandConfigEnv fills ${env:NAME} placeholders in every url, header value
// and body of cfg.
func expandConfigEnv(cfg *models.TestConfig, getenv func(string) string) error {
	do := func(at string, u, body *string, h map[string]string) error {
		var err error
		if *u, err = expandEnv(*u, getenv); err != nil {
			return fmt.Errorf("%surl: %w", at, err)
		}
		if *body, err = expandEnv(*body, getenv); err != nil {
			return fmt.Errorf("%sbody: %w", at, err)
		}
		for k, v := range h {
			if h[k], err = expandEnv(v, getenv); err != nil {
				return fmt.Errorf("%sheaders.%s: %w", at, k, err)
			}
		}
		return nil
	}
	if err := do("", &cfg.URL, &cfg.Body, cfg.Headers); err != nil {
		return err
	}
	if cfg.Scenario != nil {
		for i := range cfg.Scenario.Steps {
			st := &cfg.Scenario.Steps[i]
			if err := do(fmt.Sprintf("scenario.steps[%d].", i), &st.URL, &st.Body, st.Headers); err != nil {
				return err
			}
		}
	}
	return nil
}

var envVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// expandEnv replaces ${env:NAME} in s with getenv(NAME); $${env: stays as
// the literal ${env:.
func expandEnv(s string, getenv func(string) string) (string, error) {
	const open = "${env:"
	if !strings.Contains(s, open) {
		return s, nil
	}
	var b strings.Builder
	for {
		i := strings.Index(s, open)
		if i < 0 {
			b.WriteString(s)
			return b.String(), nil
		}
		if i > 0 && s[i-1] == '$' {
			b.WriteString(s[:i-1] + open)
			s = s[i+len(open):]
			continue
		}
		b.WriteString(s[:i])
		rest := s[i+len(open):]
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return "", fmt.Errorf("unterminated ${env: placeholder: write ${env:NAME}")
		}
		name := rest[:end]
		if !envVarName.MatchString(name) {
			return "", fmt.Errorf("${env:%s}: %q is not a valid environment variable name", name, name)
		}
		v := getenv(name)
		if v == "" {
			return "", fmt.Errorf("${env:%s} is used but the environment variable %s is not set (or is empty): set it before running", name, name)
		}
		b.WriteString(v)
		s = rest[end+1:]
	}
}

func decodeConfigFile(path string) (models.TestConfig, error) {
	var cfg models.TestConfig
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return cfg, fmt.Errorf("config file %s not found: check the path (examples/ has sample configs)", path)
		}
		return cfg, fmt.Errorf("cannot read config file %s: %w", path, err)
	}
	if strings.EqualFold(filepath.Ext(path), ".json") {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			return cfg, fmt.Errorf("config file %s: %s", path, explainJSONError(err, data))
		}
		if dec.More() {
			return cfg, fmt.Errorf("config file %s: %s", path, errMultiDoc)
		}
		return cfg, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return cfg, nil // an empty file is an empty config
		}
		return cfg, fmt.Errorf("config file %s: %s", path, explainYAMLError(err))
	}
	// A second document would be ignored, unknown fields and all.
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return cfg, fmt.Errorf("config file %s: %s", path, errMultiDoc)
	}
	return cfg, nil
}

const errMultiDoc = "the file holds more than one document (a second JSON object or a YAML ---): keep one config per file, the rest would be ignored"

// configFields lists every field name a run config can hold, at any depth.
var configFields = func() []string {
	seen := map[string]bool{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || t.PkgPath() != reflect.TypeOf(models.TestConfig{}).PkgPath() {
			return
		}
		for i := range t.NumField() {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name != "" && name != "-" {
				seen[name] = true
			}
			walk(f.Type)
		}
	}
	walk(reflect.TypeOf(models.TestConfig{}))
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}()

// fieldAliases maps names people reach for (often the CLI flag) to the config field.
var fieldAliases = map[string]string{
	"duration": "durationSeconds", "d": "durationSeconds",
	"concurrency": "workers", "c": "workers", "worker": "workers",
	"rate": "requestsPerSecond", "rps": "requestsPerSecond",
	"timeout": "timeoutSeconds", "warmup": "warmupSeconds",
	"ramp": "rampUpSeconds", "rampup": "rampUpSeconds", "ramp-up": "rampUpSeconds",
	"max-in-flight": "maxInFlight", "maxinflight": "maxInFlight",
	"header": "headers", "step": "steps", "assert": "assertions",
}

// suggestField returns the config field closest to an unknown name, or "".
func suggestField(name string) string {
	if a, ok := fieldAliases[strings.ToLower(name)]; ok {
		return a
	}
	best, bestD := "", 3 // more than 2 edits away is not a typo
	for _, f := range configFields {
		if strings.EqualFold(f, name) {
			return f
		}
		if d := editDistance(strings.ToLower(name), strings.ToLower(f)); d < bestD {
			best, bestD = f, d
		}
	}
	return best
}

func unknownField(name string) string {
	msg := fmt.Sprintf("unknown field %q", name)
	if s := suggestField(name); s != "" && s != name {
		return msg + fmt.Sprintf(" (did you mean %q?)", s)
	}
	return msg + " (see docs/guide for the config fields)"
}

var (
	yamlUnknown = regexp.MustCompile(`^line (\d+): field (\S+) not found in type \S+$`)
	yamlType    = regexp.MustCompile("^line (\\d+): cannot unmarshal !!(\\w+) `(.*)` into (\\S+)$")
)

// explainYAMLError rewrites yaml.v3 errors, which name Go types, into
// field-level advice.
func explainYAMLError(err error) string {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return "not valid YAML: " + strings.TrimPrefix(err.Error(), "yaml: ")
	}
	lines := make([]string, 0, len(te.Errors))
	for _, e := range te.Errors {
		switch m := yamlUnknown.FindStringSubmatch(e); {
		case m != nil:
			lines = append(lines, fmt.Sprintf("line %s: %s", m[1], unknownField(m[2])))
		default:
			if m := yamlType.FindStringSubmatch(e); m != nil {
				lines = append(lines, fmt.Sprintf("line %s: %q should be %s", m[1], m[3], kindWord(m[4])))
			} else {
				lines = append(lines, e)
			}
		}
	}
	return strings.Join(lines, "; ")
}

// explainJSONError turns encoding/json errors into field-level advice with
// a line number.
func explainJSONError(err error, data []byte) string {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	switch {
	case errors.As(err, &se):
		return fmt.Sprintf("line %d: not valid JSON (%v)", lineOf(data, se.Offset), se)
	case errors.As(err, &te):
		field := te.Field
		if field == "" {
			field = "the top level"
		}
		return fmt.Sprintf("line %d: %s should be %s, not a JSON %s", lineOf(data, te.Offset), field, kindWord(te.Type.String()), te.Value)
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "the JSON ends early: check for a missing } or ]"
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return unknownField(strings.Trim(name, `"`))
	}
	return err.Error()
}

// kindWord describes a Go type the way a config author thinks of it.
func kindWord(goType string) string {
	switch {
	case strings.HasPrefix(goType, "int"), strings.HasPrefix(goType, "uint"):
		return "a whole number"
	case strings.HasPrefix(goType, "float"):
		return "a number"
	case goType == "bool":
		return "true or false"
	case goType == "string":
		return "text"
	case strings.HasPrefix(goType, "map["):
		return "a mapping of names to values"
	case strings.HasPrefix(goType, "[]"):
		return "a list"
	}
	return "an object"
}

// lineOf returns the 1-based line of byte offset off in data.
func lineOf(data []byte, off int64) int {
	off = min(max(off, 0), int64(len(data)))
	return bytes.Count(data[:off], []byte("\n")) + 1
}

// editDistance is the Levenshtein distance between a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
