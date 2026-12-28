package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"

	"gopkg.in/yaml.v3"
)

// Named benchmarks: a project file (brench.yaml, brench.yml or brench.json in
// the current folder, or -f FILE) may hold several runs under benchmarks:,
// each a run config. The other top-level fields are defaults every benchmark
// starts from; a benchmark's own fields beat them (mappings such as headers
// merge key by key).
//
//	url: http://127.0.0.1:8080/
//	durationSeconds: 10
//	headers: {Accept: application/json}
//	benchmarks:
//	  home: {}
//	  api:
//	    url: http://127.0.0.1:8080/api/items
//	    requestsPerSecond: 200
//
// brench run api (or brench api) runs one; brench ls lists them.

// projectFileNames are the files brench looks for in the current folder.
var projectFileNames = []string{"brench.yaml", "brench.yml", "brench.json"}

// findProjectFile is the project file: configPath when given, else the first
// of projectFileNames in the current folder, else "".
func findProjectFile(configPath string) string {
	if configPath != "" {
		return configPath
	}
	for _, n := range projectFileNames {
		if st, err := os.Stat(n); err == nil && !st.IsDir() {
			return n
		}
	}
	return ""
}

// project is a config file read for its benchmarks.
type project struct {
	path     string
	names    []string // in file order
	defaults *yaml.Node
	entries  map[string]*yaml.Node
}

// projectDoc checks a whole project file strictly: the defaults and every
// benchmark are run configs.
type projectDoc = configDoc

// readProject reads path's benchmarks. It returns nil (and no error) for a
// file without a benchmarks: section: an ordinary config.
func readProject(path string) (*project, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil // the ordinary loader explains a missing or unreadable file
	}
	return readProjectData(path, data)
}

// readProjectData is readProject for a file already read.
func readProjectData(path string, data []byte) (*project, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || len(root.Content) == 0 {
		return nil, nil // not ours to explain: the ordinary loader reports it
	}
	doc := inlineAliases(root.Content[0])
	if doc.Kind != yaml.MappingNode {
		return nil, nil
	}
	var bench *yaml.Node
	defaults := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "benchmarks" {
			bench = doc.Content[i+1]
			continue
		}
		defaults.Content = append(defaults.Content, doc.Content[i], doc.Content[i+1])
	}
	if bench == nil {
		return nil, nil
	}
	if bench.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("config file %s: line %d: benchmarks should be a mapping of names to run configs", path, bench.Line)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var check projectDoc
	if err := allowXKeys(dec.Decode(&check), "configDoc"); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("config file %s: %s", path, explainYAMLError(err))
	}
	p := &project{path: path, defaults: defaults, entries: map[string]*yaml.Node{}}
	for i := 0; i+1 < len(bench.Content); i += 2 {
		name := bench.Content[i].Value
		if !benchNameRE.MatchString(name) {
			return nil, fmt.Errorf("config file %s: line %d: benchmark name %q: use letters, digits, - and _ (it is typed as brench run NAME)", path, bench.Content[i].Line, name)
		}
		if _, dup := p.entries[name]; dup {
			return nil, fmt.Errorf("config file %s: line %d: benchmark %q is defined twice", path, bench.Content[i].Line, name)
		}
		p.names = append(p.names, name)
		p.entries[name] = bench.Content[i+1]
	}
	if len(p.names) == 0 {
		return nil, fmt.Errorf("config file %s: benchmarks is empty: add one, for example benchmarks: {api: {url: ...}}", path)
	}
	return p, nil
}

// benchNameRE is what a benchmark name may be.
var benchNameRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)

// config is benchmark name's run config: the defaults, then its own fields,
// loaded like any config file (configdoc.go): $schema, baseUrl, vars,
// environments (-e), duration strings and allowPrivate work per benchmark,
// and an environment overlays the merged benchmark.
func (p *project) config(name string, lo loadOptions) (models.TestConfig, error) {
	data, err := p.doc(name)
	if err != nil {
		return models.TestConfig{}, err
	}
	cfg, err := loadConfigData(p.path, data, false, filepath.Dir(p.path), lo)
	if err != nil {
		return cfg, fmt.Errorf("benchmark %s: %w", name, err)
	}
	if cfg.Name == "" {
		cfg.Name = name
	}
	return cfg, nil
}

// doc is benchmark name as one config document (YAML): a copy of the
// defaults with the benchmark's own keys laid over them, mappings merged
// key by key, as an environment is (withEnvironment).
func (p *project) doc(name string) ([]byte, error) {
	entry, ok := p.entries[name]
	if !ok {
		return nil, p.unknown(name)
	}
	top, err := copyNode(p.defaults)
	if err != nil {
		return nil, fmt.Errorf("config file %s: %v", p.path, err)
	}
	if entry.Kind == yaml.MappingNode {
		over, err := copyNode(entry)
		if err != nil {
			return nil, fmt.Errorf("config file %s: benchmark %s: %v", p.path, name, err)
		}
		// A duration in one form replaces the other form of the same key.
		for _, k := range durationKeys {
			for x, y := range map[string]string{k[0]: k[1], k[1]: k[0]} {
				if mapValue(over, x) != nil {
					deleteKey(top, y)
				}
			}
		}
		mergeNode(top, over)
	}
	out, err := yaml.Marshal(top)
	if err != nil {
		return nil, fmt.Errorf("config file %s: benchmark %s: %v", p.path, name, err)
	}
	return out, nil
}

// copyNode is a deep copy of a YAML mapping (mergeNode changes its dst).
func copyNode(n *yaml.Node) (*yaml.Node, error) {
	b, err := yaml.Marshal(n)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(b, &root); err != nil {
		return nil, err
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}, nil
	}
	return root.Content[0], nil
}

// rawConfig is benchmark name's config for listing (brench ls): see
// lenientConfig.
func (p *project) rawConfig(name string, getenv func(string) string) (models.TestConfig, error) {
	data, err := p.doc(name)
	if err != nil {
		return models.TestConfig{}, err
	}
	cfg, err := lenientConfig(p.path, data, false, getenv)
	if cfg.Name == "" {
		cfg.Name = name
	}
	return cfg, err
}

// lenientConfig loads a config for showing what it points at (brench ls,
// init ci): fully when it can, else as written, so an unset ${env:NAME} is
// not an error. A file that does not decode still is.
func lenientConfig(path string, data []byte, isJSON bool, getenv func(string) string) (models.TestConfig, error) {
	cfg, err := loadConfigData(path, data, isJSON, filepath.Dir(path), loadOptions{getenv: getenv})
	if err == nil {
		return cfg, nil
	}
	doc, derr := decodeDoc(path, data, isJSON)
	if derr != nil {
		return cfg, derr
	}
	cfg = doc.TestConfig
	if n, _, e := parseSeconds(string(doc.Duration)); e == nil && cfg.DurationSeconds == 0 {
		cfg.DurationSeconds = n
	}
	// an unset ${env:NAME} in baseUrl shows as written ("${env:API}/items"),
	// not as a bare path that hides where the run would go
	if base := strings.TrimRight(doc.BaseURL, "/"); base != "" {
		if strings.HasPrefix(cfg.URL, "/") {
			cfg.URL = base + cfg.URL
		}
		if cfg.Scenario != nil {
			for i := range cfg.Scenario.Steps {
				if strings.HasPrefix(cfg.Scenario.Steps[i].URL, "/") {
					cfg.Scenario.Steps[i].URL = base + cfg.Scenario.Steps[i].URL
				}
			}
		}
	}
	return cfg, nil
}

// unknown is the error for a name the project does not have.
func (p *project) unknown(name string) error {
	msg := fmt.Sprintf("no benchmark named %q in %s (it has %s)", name, p.path, strings.Join(p.names, ", "))
	if s := flagx.Suggest(name, p.names); len(s) > 0 {
		msg += fmt.Sprintf(". Did you mean %q?", s[0])
	}
	return usageError{errors.New(msg)}
}

// pickError is the error for running a project file without a name.
func (p *project) pickError() error {
	return usagef("%s holds %d benchmarks (%s): name one, for example brench run %s", p.path, len(p.names), strings.Join(p.names, ", "), p.names[0])
}

// resolveBenchmark turns brench run NAME into the named benchmark of the
// project file. A word that is not a benchmark name is left as the URL.
func (a *App) resolveBenchmark(o *runOptions) error {
	if o.base != nil {
		return nil
	}
	word := o.url
	if word == "" || strings.Contains(word, "://") || !benchNameRE.MatchString(word) {
		return nil
	}
	path := findProjectFile(o.configPath)
	if path == "" {
		return nil
	}
	p, err := readProject(path)
	if err != nil {
		return usageError{err}
	}
	if p == nil {
		return nil
	}
	if _, ok := p.entries[word]; !ok {
		return p.unknown(word)
	}
	o.bench, o.url, o.configPath = word, "", path
	o.project = p
	a.benchName = word
	a.benchFile = absPath(path)
	return nil
}

// absPath is p made absolute (p itself when that fails).
func absPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// isBenchmarkName reports whether word names a benchmark of the project file
// in the current folder (for brench NAME and --watch).
func isBenchmarkName(word string) bool {
	if !benchNameRE.MatchString(word) {
		return false
	}
	path := findProjectFile("")
	if path == "" {
		return false
	}
	p, err := readProject(path)
	if err != nil || p == nil {
		return false
	}
	_, ok := p.entries[word]
	return ok
}

// benchmarkSuggest is the benchmark of the project file in the working
// folder closest to a mistyped word, or "".
func benchmarkSuggest(word string) string {
	path := findProjectFile("")
	if path == "" || !benchNameRE.MatchString(word) {
		return ""
	}
	p, err := readProject(path)
	if err != nil || p == nil {
		return ""
	}
	if s := flagx.Suggest(word, p.names); len(s) > 0 {
		return s[0]
	}
	return ""
}
