package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"text/template/parse"

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"

	"gopkg.in/yaml.v3"
)

// configDoc is a config file as written: a run config (models.TestConfig)
// plus keys only a file has. They are resolved when the file is loaded
// (resolveDoc), so the engine, the API and stored reports never see them.
type configDoc struct {
	// Schema is the JSON Schema an editor checks the file against; brench
	// ignores it.
	Schema      string `json:"$schema,omitempty" yaml:"$schema,omitempty"`
	configLayer `yaml:",inline"`
	// Environments are named overlays picked with -e NAME: each one holds
	// any top-level key and replaces the file's value (mappings such as
	// headers and vars are merged key by key).
	Environments map[string]configLayer `json:"environments,omitempty" yaml:"environments,omitempty"`
	// Benchmarks are named runs of a project file (brench run NAME,
	// benchmarks.go): each one is laid over the top level, which holds
	// their defaults.
	Benchmarks map[string]benchmarkDoc `json:"benchmarks,omitempty" yaml:"benchmarks,omitempty"`
}

// benchmarkDoc is one entry of benchmarks: any top-level key, and
// environments of its own (merged with the file's).
type benchmarkDoc struct {
	configLayer  `yaml:",inline"`
	Environments map[string]configLayer `json:"environments,omitempty" yaml:"environments,omitempty"`
}

// configLayer is what both the top level and an environment hold.
type configLayer struct {
	// BaseURL is joined in front of every url that has no scheme
	// (url: /health), at load time.
	BaseURL string `json:"baseUrl,omitempty" yaml:"baseUrl,omitempty"`
	// Vars are fixed values for {{.Vars.NAME}}, filled in at load time.
	Vars map[string]string `json:"vars,omitempty" yaml:"vars,omitempty"`
	// Duration, Warmup, RampUp and Timeout take a duration such as 30s or
	// 2m, as the flags do: the same as durationSeconds and friends.
	Duration models.Text `json:"duration,omitempty" yaml:"duration,omitempty"`
	Warmup   models.Text `json:"warmup,omitempty" yaml:"warmup,omitempty"`
	RampUp   models.Text `json:"rampUp,omitempty" yaml:"rampUp,omitempty"`
	Timeout  models.Text `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	// AllowPrivate lets this config reach loopback and private addresses,
	// like --allow-private. It is local to the file (a CLI run), shown by
	// --dry-run and in a note.
	AllowPrivate bool `json:"allowPrivate,omitempty" yaml:"allowPrivate,omitempty"`

	models.TestConfig `yaml:",inline"`
}

// durationKeys pairs each duration key with the whole-seconds field it sets.
var durationKeys = [][2]string{{"duration", "durationSeconds"}, {"warmup", "warmupSeconds"}, {"rampUp", "rampUpSeconds"}, {"timeout", "timeoutSeconds"}}

// configInfo is what loading a config found out, for notes, --dry-run,
// --once and validate. Values read from the environment are kept only to
// hide them again in what brench prints.
type configInfo struct {
	path         string   // the file; stdinName for -f -
	env          string   // the environment picked with -e
	envs         []string // the environments the file has, sorted
	envFile      string   // --env-file
	baseURL      string
	vars         []configVar
	allowPrivate bool
	secrets      map[string]string // ${env:NAME} values used, by name
	// durationForms maps the seconds key (durationSeconds) to the
	// duration form the file used instead (duration), for messages
	durationForms map[string]string
}

// fileWords rewrites a limit error so it names the key the file used:
// "durationSeconds in a config file" reads "duration in a config file" when
// the file wrote duration: 2h. Other errors come back as they are.
func (i *configInfo) fileWords(err error) error {
	if i == nil || err == nil || len(i.durationForms) == 0 {
		return err
	}
	msg := err.Error()
	for long, short := range i.durationForms {
		msg = strings.ReplaceAll(msg, long+" in a config file", short+" in a config file")
	}
	if msg == err.Error() {
		return err
	}
	return fileWordsError{msg, err}
}

// fileWordsError is an error with new words that still unwraps to the
// original (errors.Is(err, loadtest.ErrPrivateAddress) keeps working).
type fileWordsError struct {
	msg string
	err error
}

func (e fileWordsError) Error() string { return e.msg }
func (e fileWordsError) Unwrap() error { return e.err }

// configVar is one entry of vars:, as resolved.
type configVar struct {
	name, value string
	env         []string // the variables its value came from
}

// loadOptions say how to load a config beyond the file itself.
type loadOptions struct {
	env    string            // -e NAME
	file   map[string]string // --env-file values (the environment wins)
	info   *configInfo       // filled when non-nil
	getenv func(string) string
}

func (o loadOptions) lookup() envexpand.Lookup {
	inner := envexpand.FromEnv(func(n string) string {
		if v := o.getenv(n); v != "" {
			return v
		}
		return o.file[n]
	})
	return func(name string) (string, error) {
		v, err := inner(name)
		if err == nil && o.info != nil {
			if o.info.secrets == nil {
				o.info.secrets = map[string]string{}
			}
			o.info.secrets[name] = v
		}
		return v, err
	}
}

// decodeDoc decodes a config strictly: unknown keys are errors, with the
// line and the key the user probably meant.
func decodeDoc(name string, data []byte, isJSON bool) (configDoc, error) {
	var doc configDoc
	if isJSON {
		dec := json.NewDecoder(bytes.NewReader(blankJSONXKeys(data)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&doc); err != nil {
			return doc, fmt.Errorf("config file %s: %s", name, explainJSONError(err, data))
		}
		if dec.More() {
			return doc, fmt.Errorf("config file %s: %s", name, errMultiDoc)
		}
		return doc, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := allowXKeys(dec.Decode(&doc), "configDoc"); err != nil {
		if errors.Is(err, io.EOF) {
			return doc, nil // an empty file is an empty config
		}
		return doc, fmt.Errorf("config file %s: %s", name, explainYAMLError(err))
	}
	var root yaml.Node
	if yaml.Unmarshal(data, &root) == nil {
		if err := checkWholeNumbers(inlineAliases(&root), reflect.TypeOf(doc)); err != nil {
			return doc, fmt.Errorf("config file %s: %v", name, err)
		}
	}
	// A second document would be ignored, unknown fields and all.
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return doc, fmt.Errorf("config file %s: %s", name, errMultiDoc)
	}
	return doc, nil
}

// envNames lists a document's environments, sorted.
func (d configDoc) envNames() []string {
	out := make([]string, 0, len(d.Environments))
	for n := range d.Environments {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// withEnvironment returns doc with environment env laid over its top level.
// Mappings merge key by key (headers, vars, tls, ...); anything else,
// lists included, is replaced.
func withEnvironment(name string, data []byte, doc configDoc, env string) (configDoc, error) {
	names := doc.envNames()
	if _, ok := doc.Environments[env]; !ok {
		if len(names) == 0 {
			return doc, fmt.Errorf("-e %s: config file %s has no environments: section (see docs/guide/config.md#environments)", env, name)
		}
		msg := fmt.Sprintf("-e %s: config file %s has no environment %q", env, name, env)
		if s := flagx.Suggest(env, names); len(s) > 0 {
			msg += fmt.Sprintf(" (did you mean %q?)", s[0])
		}
		return doc, fmt.Errorf("%s; it has: %s", msg, strings.Join(names, ", "))
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || len(root.Content) == 0 {
		return doc, fmt.Errorf("config file %s: cannot read environment %q", name, env)
	}
	top := inlineAliases(root.Content[0])
	if top.Kind != yaml.MappingNode {
		return doc, fmt.Errorf("config file %s: cannot read environment %q", name, env)
	}
	var over *yaml.Node
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value != "environments" {
			continue
		}
		envs := top.Content[i+1]
		for j := 0; j+1 < len(envs.Content); j += 2 {
			if envs.Content[j].Value == env {
				over = envs.Content[j+1]
			}
		}
		top.Content = append(top.Content[:i:i], top.Content[i+2:]...)
		break
	}
	if over != nil && over.Kind == yaml.MappingNode {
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
		return doc, fmt.Errorf("config file %s: environment %q: %v", name, env, err)
	}
	merged, err := decodeDoc(name, out, false)
	if err != nil {
		return doc, fmt.Errorf("%v (with environment %q)", err, env)
	}
	merged.Environments = doc.Environments
	return merged, nil
}

// inlineAliases returns n with every alias (*name) replaced by a copy of
// what it names and every merge key (<<: *name) written out, so parts of
// a file can be moved and merged on their own (environments, benchmarks)
// and keep their meaning. Anchors are dropped.
func inlineAliases(n *yaml.Node) *yaml.Node {
	return inlineDepth(n, 0)
}

func inlineDepth(n *yaml.Node, depth int) *yaml.Node {
	if n == nil {
		return nil
	}
	if depth > 64 { // an alias that contains itself
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}
	}
	if n.Kind == yaml.AliasNode {
		return inlineDepth(n.Alias, depth+1)
	}
	c := *n
	c.Anchor = ""
	c.Content = make([]*yaml.Node, len(n.Content))
	for i, ch := range n.Content {
		c.Content[i] = inlineDepth(ch, depth+1)
	}
	if c.Kind != yaml.MappingNode {
		return &c
	}
	// <<: merges keys the mapping does not set itself (the first merged
	// mapping wins over later ones).
	var own, merged []*yaml.Node
	for i := 0; i+1 < len(c.Content); i += 2 {
		k, v := c.Content[i], c.Content[i+1]
		if k.Kind == yaml.ScalarNode && k.Tag == "!!merge" {
			switch v.Kind {
			case yaml.MappingNode:
				merged = append(merged, v)
				continue
			case yaml.SequenceNode:
				merged = append(merged, v.Content...)
				continue
			}
		}
		own = append(own, k, v)
	}
	if len(merged) == 0 {
		return &c
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(own); i += 2 {
		seen[own[i].Value] = true
	}
	for _, m := range merged {
		if m.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(m.Content); i += 2 {
			if !seen[m.Content[i].Value] {
				seen[m.Content[i].Value] = true
				own = append(own, m.Content[i], m.Content[i+1])
			}
		}
	}
	c.Content = own
	return &c
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func deleteKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i:i], m.Content[i+2:]...)
			return
		}
	}
}

// mergeNode lays mapping src over mapping dst.
func mergeNode(dst, src *yaml.Node) {
	for i := 0; i+1 < len(src.Content); i += 2 {
		k, v := src.Content[i], src.Content[i+1]
		if d := mapValue(dst, k.Value); d != nil {
			if d.Kind == yaml.MappingNode && v.Kind == yaml.MappingNode {
				mergeNode(d, v)
				continue
			}
			*d = *v
			continue
		}
		dst.Content = append(dst.Content, k, v)
	}
}

// resolveDoc turns a decoded document into the run config: durations to
// seconds, ${env:NAME} filled, vars filled into templates and baseUrl
// joined to relative URLs. name is the file for messages.
func resolveDoc(name string, doc configDoc, o loadOptions) (models.TestConfig, error) {
	cfg := doc.TestConfig
	fail := func(err error) (models.TestConfig, error) { return cfg, fmt.Errorf("config file %s: %w", name, err) }
	for _, d := range []struct {
		key, secKey string
		text        models.Text
		dst         *int
	}{
		{"duration", "durationSeconds", doc.Duration, &cfg.DurationSeconds},
		{"warmup", "warmupSeconds", doc.Warmup, &cfg.WarmupSeconds},
		{"rampUp", "rampUpSeconds", doc.RampUp, &cfg.RampUpSeconds},
		{"timeout", "timeoutSeconds", doc.Timeout, &cfg.TimeoutSeconds},
	} {
		if d.text == "" {
			continue
		}
		if *d.dst != 0 {
			return fail(fmt.Errorf("%s and %s set the same thing: keep one", d.key, d.secKey))
		}
		n, _, err := parseSeconds(string(d.text))
		if err != nil || n < 0 {
			return fail(fmt.Errorf("%s: %q is not a duration: write 30s, 2m, 1m30s or a number of seconds", d.key, string(d.text)))
		}
		if n == 0 && (d.key == "duration" || d.key == "timeout") {
			// 0 is "not set" below this point: the 10 s default would run
			// in its place, as -d 0 did
			return fail(fmt.Errorf("%s: %q is zero, which would run the 10s default: give a length such as 30s, or leave %s out", d.key, string(d.text), d.key))
		}
		*d.dst = n
		if o.info != nil {
			if o.info.durationForms == nil {
				o.info.durationForms = map[string]string{}
			}
			o.info.durationForms[d.secKey] = d.key
		}
	}
	look := o.lookup()
	info := o.info
	if info == nil {
		info = &configInfo{}
	}
	info.allowPrivate = doc.AllowPrivate

	base, err := envexpand.String(strings.TrimSpace(doc.BaseURL), look)
	if err != nil {
		return fail(fmt.Errorf("baseUrl: %w", err))
	}
	if base != "" {
		if err := checkConfigBaseURL(base, cfg.Protocol); err != nil {
			return fail(err)
		}
	}
	info.baseURL = base

	vars := map[string]string{}
	names := make([]string, 0, len(doc.Vars))
	for n := range doc.Vars {
		names = append(names, n)
	}
	sort.Strings(names)
	extracted := extractedNames(cfg)
	for _, n := range names {
		if !envexpand.ValidName(n) {
			return fail(fmt.Errorf("vars.%s: a var name is letters, digits and _, not starting with a digit ({{.Vars.%s}} could not use it)", n, n))
		}
		if step, ok := extracted[n]; ok {
			return fail(fmt.Errorf("vars.%s: %s also extracts %q, so {{.Vars.%s}} would mean two things: rename one", n, step, n, n))
		}
		v, err := envexpand.String(doc.Vars[n], look)
		if err != nil {
			return fail(fmt.Errorf("vars.%s: %w", n, err))
		}
		vars[n] = v
		info.vars = append(info.vars, configVar{name: n, value: v, env: envexpand.Names(doc.Vars[n])})
	}

	if err := envexpand.Config(&cfg, look); err != nil {
		return fail(err)
	}
	// baseUrl first: a var in a relative url ("items/{{.Vars.id}}",
	// "?q={{.Vars.q}}") is escaped for the part of the full URL it lands in.
	if err := joinBaseURL(&cfg, base); err != nil {
		return fail(err)
	}
	if len(vars) > 0 {
		if err := fillVars(&cfg, vars); err != nil {
			return fail(err)
		}
	}
	return cfg, nil
}

// checkConfigBaseURL accepts an absolute http(s) or ws(s) URL with a literal host.
func checkConfigBaseURL(base, protocol string) error {
	if protocol == models.ProtocolGRPC {
		return fmt.Errorf("baseUrl is for HTTP and WebSocket configs; a gRPC config names its target in url (host:port)")
	}
	if strings.Contains(base, "{{") {
		return fmt.Errorf("baseUrl %q: the scheme, host and port cannot come from a template (brench checks the target before the run); write the host out, or use ${env:NAME} to fill it when the file is loaded", base)
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return fmt.Errorf("baseUrl %q is not an absolute URL: write it like https://api.example.com or http://127.0.0.1:8080/v1", base)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "ws", "wss":
	default:
		return fmt.Errorf("baseUrl %q: use http://, https://, ws:// or wss://", base)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("baseUrl %q: leave the query out of baseUrl and put it in each url", base)
	}
	return nil
}

// joinBaseURL puts base in front of every url without a scheme. Without a
// base, a url that is only a path gets advice instead of the engine's "no
// scheme".
func joinBaseURL(cfg *models.TestConfig, base string) error {
	join := func(at, u string) (string, error) {
		if strings.Contains(u, "://") || (cfg.Protocol == models.ProtocolGRPC && at == "url") {
			return u, nil
		}
		if base == "" {
			if strings.HasPrefix(u, "/") {
				return u, fmt.Errorf("%s %q is a path: add baseUrl: https://your-host at the top of the file (or write the full URL)", at, u)
			}
			return u, nil
		}
		b := strings.TrimRight(base, "/")
		switch {
		case u == "":
			return base, nil
		case strings.HasPrefix(u, "/"), strings.HasPrefix(u, "?"):
			return b + u, nil
		}
		return b + "/" + u, nil
	}
	hasSteps := cfg.Scenario != nil && len(cfg.Scenario.Steps) > 0
	var err error
	if cfg.URL != "" || (base != "" && !hasSteps) {
		if cfg.URL, err = join("url", cfg.URL); err != nil {
			return err
		}
	}
	if hasSteps {
		sc := *cfg.Scenario
		sc.Steps = append([]models.Step(nil), sc.Steps...)
		for i := range sc.Steps {
			at := fmt.Sprintf("scenario.steps[%d].url", i)
			if sc.Steps[i].URL == "" && base == "" {
				continue
			}
			if sc.Steps[i].URL, err = join(at, sc.Steps[i].URL); err != nil {
				return err
			}
		}
		cfg.Scenario = &sc
	}
	return nil
}

// extractedNames maps each variable a step extracts to the step, named for
// messages.
func extractedNames(cfg models.TestConfig) map[string]string {
	out := map[string]string{}
	if cfg.Scenario == nil {
		return out
	}
	for i, st := range cfg.Scenario.Steps {
		for n := range st.Extract {
			if _, ok := out[n]; !ok {
				label := fmt.Sprintf("scenario.steps[%d]", i)
				if st.Name != "" {
					label += " (" + st.Name + ")"
				}
				out[n] = label
			}
		}
	}
	return out
}

// fillVars writes the vars into every template that uses them: url,
// headers and body (top level and steps), the checks' contains,
// notContains and equals, websocket.message and expect, and grpc.data. {{.Vars.NAME}} becomes the quoted value, so functions around it
// ({{queryescape .Vars.q}}) still apply and the URL keeps its escaping.
func fillVars(cfg *models.TestConfig, vars map[string]string) error {
	var err error
	fill := func(at string, s *string) {
		if err != nil {
			return
		}
		var out string
		if out, err = substituteVars(*s, vars, strings.HasSuffix(at, "url")); err != nil {
			err = fmt.Errorf("%s: %w", at, err)
			return
		}
		*s = out
	}
	fillReq := func(at string, u, body *string, h map[string]string, checks []models.Check) (map[string]string, []models.Check) {
		fill(at+"url", u)
		fill(at+"body", body)
		var nh map[string]string
		if h != nil {
			nh = make(map[string]string, len(h))
			for k, v := range h {
				fill(at+"headers."+k, &v)
				nh[k] = v
			}
		}
		nc := append([]models.Check(nil), checks...)
		for i := range nc {
			fill(fmt.Sprintf("%scheck[%d].contains", at, i), &nc[i].Contains)
			fill(fmt.Sprintf("%scheck[%d].notContains", at, i), &nc[i].NotContains)
			if nc[i].Equals != nil {
				e := string(*nc[i].Equals)
				fill(fmt.Sprintf("%scheck[%d].equals", at, i), &e)
				t := models.Text(e)
				nc[i].Equals = &t
			}
		}
		return nh, nc
	}
	cfg.Headers, cfg.Check = fillReq("", &cfg.URL, &cfg.Body, cfg.Headers, cfg.Check)
	// WebSocket and gRPC payloads take vars too (copies: the structs may
	// be shared with the file's other benchmarks).
	if cfg.WebSocket != nil {
		ws := *cfg.WebSocket
		fill("websocket.message", &ws.Message)
		fill("websocket.expect", &ws.Expect)
		cfg.WebSocket = &ws
	}
	if cfg.GRPC != nil {
		g := *cfg.GRPC
		fill("grpc.data", &g.Data)
		cfg.GRPC = &g
	}
	if cfg.Scenario != nil {
		sc := *cfg.Scenario
		sc.Steps = append([]models.Step(nil), sc.Steps...)
		for i := range sc.Steps {
			st := &sc.Steps[i]
			st.Headers, st.Check = fillReq(fmt.Sprintf("scenario.steps[%d].", i), &st.URL, &st.Body, st.Headers, st.Check)
		}
		cfg.Scenario = &sc
	}
	return err
}

// substituteVars replaces .Vars.NAME in the template s with the quoted
// value of vars[NAME]. An action left with nothing but the value
// ({{.Vars.NAME}}) becomes plain text, escaped in a URL (isURL) the way the
// engine escapes a template value there. Text without {{ is returned as
// is; so is a template that does not parse (the run then reports it).
func substituteVars(s string, vars map[string]string, isURL bool) (string, error) {
	if !strings.Contains(s, "{{") || !strings.Contains(s, ".Vars.") {
		return s, nil
	}
	t := parse.New("vars")
	t.Mode = parse.SkipFuncCheck
	if _, err := t.Parse(s, "{{", "}}", map[string]*parse.Tree{}); err != nil || t.Root == nil {
		return s, nil
	}
	changed := false
	var walk func(n parse.Node)
	fixArgs := func(args []parse.Node) {
		for i, a := range args {
			if f, ok := a.(*parse.FieldNode); ok && len(f.Ident) == 2 && f.Ident[0] == "Vars" {
				if v, ok := vars[f.Ident[1]]; ok {
					args[i] = &parse.StringNode{NodeType: parse.NodeString, Pos: f.Pos, Quoted: strconv.Quote(v), Text: v}
					changed = true
					continue
				}
			}
			walk(a)
		}
	}
	walk = func(n parse.Node) {
		switch n := n.(type) {
		case *parse.ListNode:
			if n == nil {
				return
			}
			for _, c := range n.Nodes {
				walk(c)
			}
		case *parse.ActionNode:
			walk(n.Pipe)
		case *parse.PipeNode:
			if n == nil {
				return
			}
			for _, c := range n.Cmds {
				fixArgs(c.Args)
			}
		case *parse.IfNode:
			walk(n.Pipe)
			walk(n.List)
			walk(n.ElseList)
		case *parse.RangeNode:
			walk(n.Pipe)
			walk(n.List)
			walk(n.ElseList)
		case *parse.WithNode:
			walk(n.Pipe)
			walk(n.List)
			walk(n.ElseList)
		case *parse.ChainNode:
			walk(n.Node)
		}
	}
	walk(t.Root)
	if !changed {
		return s, nil
	}
	// {{"value"}} on its own becomes text.
	var sofar strings.Builder
	for i, n := range t.Root.Nodes {
		switch n := n.(type) {
		case *parse.TextNode:
			sofar.Write(n.Text)
		case *parse.ActionNode:
			lit, ok := literalAction(n)
			if !ok || strings.Contains(lit, "{{") {
				sofar.WriteString(n.String())
				continue
			}
			if isURL {
				switch urlPart(sofar.String()) {
				case "path":
					lit = url.PathEscape(lit)
				case "query":
					lit = url.QueryEscape(lit)
				}
			}
			t.Root.Nodes[i] = &parse.TextNode{NodeType: parse.NodeText, Pos: n.Pos, Text: []byte(lit)}
			sofar.WriteString(lit)
		default:
			sofar.WriteString(n.String())
		}
	}
	return t.Root.String(), nil
}

// literalAction returns the text of an action that only prints a string
// literal ({{"x"}}).
func literalAction(a *parse.ActionNode) (string, bool) {
	p := a.Pipe
	if p == nil || len(p.Decl) > 0 || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 1 {
		return "", false
	}
	s, ok := p.Cmds[0].Args[0].(*parse.StringNode)
	if !ok {
		return "", false
	}
	return s.Text, true
}

// urlPart says where text written so far ends in a URL: "prefix" (scheme
// and host), "path", "query" or "fragment" (as the engine's URL escaping
// decides it, internal/loadtest/urlescape.go).
func urlPart(prefix string) string {
	rest := prefix
	if i := strings.Index(prefix, "://"); i >= 0 {
		rest = prefix[i+3:]
		j := strings.IndexAny(rest, "/?#")
		if j < 0 {
			return "prefix"
		}
		rest = rest[j:]
	} else if !strings.HasPrefix(prefix, "/") {
		return "prefix"
	}
	switch {
	case strings.Contains(rest, "#"):
		return "fragment"
	case strings.Contains(rest, "?"):
		return "query"
	}
	return "path"
}

// readEnvFile reads a dotenv file: NAME=value lines, # comments, blank
// lines, an optional "export " and single or double quotes. Errors name the
// line, never a value.
func readEnvFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("--env-file %s not found", path)
		}
		return nil, fmt.Errorf("--env-file %s: %v", path, err)
	}
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	line := 0
	for sc.Scan() {
		line++
		t := strings.TrimSpace(sc.Text())
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		t = strings.TrimSpace(strings.TrimPrefix(t, "export "))
		name, val, ok := strings.Cut(t, "=")
		name = strings.TrimSpace(name)
		if !ok || !envexpand.ValidName(name) {
			return nil, fmt.Errorf("--env-file %s line %d: want NAME=value", path, line)
		}
		val = strings.TrimSpace(val)
		switch {
		case len(val) >= 2 && val[0] == '"':
			end := strings.LastIndexByte(val, '"')
			if end == 0 {
				return nil, fmt.Errorf("--env-file %s line %d: the value of %s has no closing \"", path, line, name)
			}
			uq, err := strconv.Unquote(val[:end+1])
			if err != nil {
				uq = val[1:end]
			}
			val = uq
		case len(val) >= 1 && val[0] == '"', len(val) >= 1 && val[0] == '\'' && strings.Count(val, "'") < 2:
			return nil, fmt.Errorf("--env-file %s line %d: the value of %s has no closing quote", path, line, name)
		case len(val) >= 2 && val[0] == '\'':
			val = val[1:strings.LastIndexByte(val, '\'')]
		default:
			if i := strings.Index(val, " #"); i >= 0 {
				val = strings.TrimSpace(val[:i])
			}
		}
		out[name] = val
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("--env-file %s: %v", path, err)
	}
	return out, nil
}

// blankJSONXKeys is a JSON config with its top-level x-* keys (ignored, as
// in YAML) overwritten by spaces, newlines kept, so every error still names
// its line. Data that is not a JSON object comes back as it is.
func blankJSONXKeys(data []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return data
	}
	type seg struct {
		start, end int64
		drop       bool
	}
	var segs []seg
	for dec.More() {
		start := dec.InputOffset() // after the previous value: its comma is in this segment
		k, err := dec.Token()
		if err != nil {
			return data
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return data
		}
		key, _ := k.(string)
		segs = append(segs, seg{start, dec.InputOffset(), strings.HasPrefix(key, "x-")})
	}
	out := append([]byte(nil), data...)
	blank := func(from, to int64) {
		for i := from; i < to; i++ {
			if out[i] != '\n' && out[i] != '\r' {
				out[i] = ' '
			}
		}
	}
	kept := false
	for _, s := range segs {
		switch {
		case s.drop:
			blank(s.start, s.end)
		case !kept:
			// the first key kept: a comma before it followed a dropped key
			if i := bytes.IndexByte(out[s.start:s.end], ','); i >= 0 && len(bytes.TrimSpace(out[s.start:s.start+int64(i)])) == 0 {
				blank(s.start+int64(i), s.start+int64(i)+1)
			}
			kept = true
		default:
			kept = true
		}
	}
	return out
}
