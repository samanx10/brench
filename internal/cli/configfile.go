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

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/textenc"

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
// as the literal text ${env:NAME}. Relative file paths in the config
// (tls.caFile, grpc.protoset, data.file, ...) are made relative to the
// config file's directory (resolveConfigPaths).
func LoadConfigFileEnv(path string, getenv func(string) string) (models.TestConfig, error) {
	return loadConfigFile(path, loadOptions{getenv: getenv})
}

func loadConfigFile(path string, o loadOptions) (models.TestConfig, error) {
	data, err := readConfigFile(path)
	if err != nil {
		return models.TestConfig{}, err
	}
	return loadConfigData(path, data, isJSONConfig(path, data), filepath.Dir(path), o)
}

// stdinName names a config read with -f - in messages.
const stdinName = "<stdin>"

// LoadConfigReader is LoadConfigFileEnv for a config read from r (brench run
// -f -): JSON when it starts with {, YAML otherwise. Relative paths in it are
// relative to the current directory.
func LoadConfigReader(r io.Reader, getenv func(string) string) (models.TestConfig, error) {
	return loadConfigReader(r, loadOptions{getenv: getenv})
}

func loadConfigReader(r io.Reader, o loadOptions) (models.TestConfig, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxConfigBytes+1))
	if err != nil {
		return models.TestConfig{}, fmt.Errorf("cannot read the config from stdin: %w", err)
	}
	if len(data) > maxConfigBytes {
		return models.TestConfig{}, fmt.Errorf("the config on stdin is over %d MiB: pass a file with -f FILE", maxConfigBytes>>20)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return models.TestConfig{}, fmt.Errorf("-f - reads the config from stdin, but stdin was empty: pipe one in (cat brench.yaml | brench run -f -)")
	}
	data = textenc.Decode(data)
	return loadConfigData(stdinName, data, isJSONConfig("", data), ".", o)
}

// maxConfigBytes bounds a config read from stdin.
const maxConfigBytes = 16 << 20

// isJSONConfig: a .json file, or (with no extension to go by) text that
// starts with {.
func isJSONConfig(path string, data []byte) bool {
	if path != "" {
		return strings.EqualFold(filepath.Ext(path), ".json")
	}
	t := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	return len(t) > 0 && t[0] == '{'
}

func readConfigFile(path string) ([]byte, error) {
	if isDir(path) {
		return nil, fmt.Errorf("config file %s is a directory: give the path of a file inside it", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("config file %s not found: check the path (examples/ has sample configs)", path)
		}
		return nil, fmt.Errorf("cannot read config file %s: %w", path, err)
	}
	return textenc.Decode(data), nil
}

// loadConfigData decodes, expands and resolves a config. name is the file
// (or stdinName) for messages, dir the directory relative paths start from.
func loadConfigData(name string, data []byte, isJSON bool, dir string, o loadOptions) (models.TestConfig, error) {
	if o.getenv == nil {
		o.getenv = func(string) string { return "" }
	}
	doc, err := decodeDoc(name, data, isJSON)
	if err != nil {
		return models.TestConfig{}, err
	}
	if len(doc.Benchmarks) > 0 {
		// a project file reaches here only from stdin: names need a file
		return models.TestConfig{}, fmt.Errorf("config %s holds benchmarks: save it as brench.yaml and run one by name (brench run NAME)", name)
	}
	if o.info != nil {
		o.info.path, o.info.env, o.info.envs = name, o.env, doc.envNames()
	}
	if o.env != "" {
		if doc, err = withEnvironment(name, data, doc, o.env); err != nil {
			return models.TestConfig{}, err
		}
	}
	cfg, err := resolveDoc(name, doc, o)
	if err != nil {
		return cfg, err
	}
	resolveConfigPaths(&cfg, dir)
	return cfg, nil
}

// configNames are the files brench run looks for in the current directory
// when it is given neither a URL nor -f (brench init writes the first).
var configNames = []string{"brench.yaml", "brench.yml", "brench.json"}

// findConfig returns the first of configNames in dir ("" if none) and the
// others that are there too.
func findConfig(dir string) (string, []string) {
	var found []string
	for _, n := range configNames {
		if st, err := os.Stat(filepath.Join(dir, n)); err == nil && st.Mode().IsRegular() {
			found = append(found, n)
		}
	}
	if len(found) == 0 {
		return "", nil
	}
	if len(found) == 1 {
		return found[0], nil
	}
	return found[0], found[1:]
}

// expandEnv replaces ${env:NAME} in s with getenv(NAME); $${env: stays as
// the literal ${env:.
func expandEnv(s string, getenv func(string) string) (string, error) {
	return envexpand.String(s, envexpand.FromEnv(getenv))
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
		if t.Kind() != reflect.Struct || t.PkgPath() != reflect.TypeOf(models.TestConfig{}).PkgPath() && t.PkgPath() != reflect.TypeOf(configDoc{}).PkgPath() {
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
	walk(reflect.TypeOf(configDoc{}))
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
	"checks": "check", "rows": "data", "feeder": "data", "csv": "data",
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
		// On a tie, the name of the same length wins ("headres": headers, not header).
		if d := editDistance(strings.ToLower(name), strings.ToLower(f)); d < bestD || d == bestD && best != "" && lenGap(f, name) < lenGap(best, name) {
			best, bestD = f, d
		}
	}
	return best
}

func lenGap(a, b string) int {
	if len(a) > len(b) {
		return len(a) - len(b)
	}
	return len(b) - len(a)
}

func unknownField(name string) string {
	msg := fmt.Sprintf("unknown field %q", name)
	if strings.HasPrefix(name, "x-") {
		return msg + " (x- keys, for YAML anchors, are ignored only at the top level)"
	}
	if s := suggestField(name); s != "" && s != name {
		return msg + fmt.Sprintf(" (did you mean %q?)", s)
	}
	return msg + " (see docs/guide for the config fields)"
}

// allowXKeys drops, from a YAML decode error, the unknown-field errors for
// top-level x-* keys (in type topType): like docker compose, a config may
// hold YAML anchors under x-common: &common and use them below with
// <<: *common. It returns nil when nothing else was wrong. yaml.v3 decodes
// every other field before it reports a TypeError, so the result is whole.
func allowXKeys(err error, topType string) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return err
	}
	var rest []string
	for _, e := range te.Errors {
		m := yamlXKey.FindStringSubmatch(e)
		if m != nil && m[2] == topType {
			continue
		}
		rest = append(rest, e)
	}
	if len(rest) == 0 {
		return nil
	}
	return &yaml.TypeError{Errors: rest}
}

var (
	yamlXKey    = regexp.MustCompile(`^line \d+: field x-\S* not found in type (\S+\.)?(\S+)$`)
	yamlUnknown = regexp.MustCompile(`^line (\d+): field (\S+) not found in type \S+$`)
	yamlType    = regexp.MustCompile("^line (\\d+): cannot unmarshal !!(\\w+) `(.*)` into (\\S+)$")
)

// checkWholeNumbers refuses a YAML number with a fraction where the config
// wants a whole number (workers: 1.5): yaml.v3 would cut it to 1 without a
// word, where a JSON config is refused. It also refuses YAML 1.1 words for
// a boolean (allowPrivate: yes, y, on): yaml.v3 reads them as true, but
// YAML 1.2, JSON, the schema and editors read them as text, so the file
// would mean one thing to brench and another to every other tool.
func checkWholeNumbers(n *yaml.Node, t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if n == nil {
		return nil
	}
	if n.Kind == yaml.DocumentNode {
		for _, c := range n.Content {
			if err := checkWholeNumbers(c, t); err != nil {
				return err
			}
		}
		return nil
	}
	switch t.Kind() {
	case reflect.Bool:
		if n.Kind == yaml.ScalarNode && n.Tag != "!!bool" && n.Tag != "!!null" {
			return fmt.Errorf("line %d: %q should be true or false", n.Line, n.Value)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n.Kind == yaml.ScalarNode && n.Tag == "!!float" {
			return fmt.Errorf("line %d: %q should be a whole number", n.Line, n.Value)
		}
	case reflect.Slice, reflect.Array:
		if n.Kind == yaml.SequenceNode {
			for _, c := range n.Content {
				if err := checkWholeNumbers(c, t.Elem()); err != nil {
					return err
				}
			}
		}
	case reflect.Map:
		if n.Kind == yaml.MappingNode {
			for i := 1; i < len(n.Content); i += 2 {
				if err := checkWholeNumbers(n.Content[i], t.Elem()); err != nil {
					return err
				}
			}
		}
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return nil
		}
		fields := yamlFields(t)
		for i := 0; i+1 < len(n.Content); i += 2 {
			if ft, ok := fields[n.Content[i].Value]; ok {
				if err := checkWholeNumbers(n.Content[i+1], ft); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// yamlFields maps the YAML keys of a struct (inline structs included) to
// their field types.
func yamlFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("yaml")
		name, opts, _ := strings.Cut(tag, ",")
		if strings.Contains(opts, "inline") {
			for k, v := range yamlFields(f.Type) {
				out[k] = v
			}
			continue
		}
		if !f.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		out[name] = f.Type
	}
	return out
}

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
