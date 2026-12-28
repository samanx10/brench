// Package envexpand fills ${env:NAME} placeholders in run configs. The CLI
// fills them from the whole environment; brench serve and brench mcp only
// when their operator opts in, and only for an allowlist of names, so a
// remote caller cannot read arbitrary environment variables.
package envexpand

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/samanx10/brench/internal/models"
)

// Lookup returns the value for a variable name, or an error that says why
// it cannot be used.
type Lookup func(name string) (string, error)

// ErrUnset marks a lookup error for a variable that is unset or empty: a
// placeholder with a default (${env:NAME:-default}) then uses the default.
// Other lookup errors (an allowlist refusal) stay errors.
var ErrUnset = errors.New("environment variable not set")

type unsetError struct{ name string }

func (e unsetError) Error() string {
	return fmt.Sprintf("${env:%s} is used but the environment variable %s is not set (or is empty): set it before running (or give a default: ${env:%s:-value})", e.name, e.name, e.name)
}

func (e unsetError) Is(target error) bool { return target == ErrUnset }

// FromEnv looks names up with getenv; unset or empty is an error, so a
// missing secret fails before any load is sent.
func FromEnv(getenv func(string) string) Lookup {
	return func(name string) (string, error) {
		v := getenv(name)
		if v == "" {
			return "", unsetError{name}
		}
		return v, nil
	}
}

// Allowlist looks up only the names in allow; any other name is refused
// without reading the environment. who names the setting in errors, for
// example "brench serve --env-allow".
func Allowlist(allow []string, getenv func(string) string, who string) Lookup {
	ok := map[string]bool{}
	for _, n := range allow {
		ok[n] = true
	}
	inner := FromEnv(getenv)
	return func(name string) (string, error) {
		if !ok[name] {
			return "", fmt.Errorf("${env:%s} is refused: %s is not in the allowlist of this server (%s); the operator must add it", name, name, who)
		}
		return inner(name)
	}
}

// ParseAllow splits a comma-separated list of variable names and checks
// each one.
func ParseAllow(list string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.Split(list, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !ValidName(p) {
			return nil, fmt.Errorf("%q is not a valid environment variable name", p)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out, nil
}

var name = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidName reports whether s can be an environment variable name.
func ValidName(s string) bool { return name.MatchString(s) }

// Has reports whether s holds a ${env: placeholder (not the $${env: escape).
func Has(s string) bool {
	for {
		i := strings.Index(s, "${env:")
		if i < 0 {
			return false
		}
		if i == 0 || s[i-1] != '$' {
			return true
		}
		s = s[i+6:]
	}
}

// String replaces ${env:NAME} in s with lookup(NAME); $${env: stays as the
// literal ${env:. ${env:NAME:-default} gives default when NAME is unset or
// empty, and ${env:NAME:?message} fails with message (as in a POSIX shell).
// A default or message ends at the first }.
func String(s string, lookup Lookup) (string, error) {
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
		n, op, arg := splitPlaceholder(rest[:end])
		if !ValidName(n) {
			return "", fmt.Errorf("${env:%s}: %q is not a valid environment variable name (a default is written ${env:NAME:-default})", rest[:end], n)
		}
		v, err := lookup(n)
		switch {
		case err == nil:
		case errors.Is(err, ErrUnset) && op == ":-":
			v = arg
		case errors.Is(err, ErrUnset) && op == ":?":
			if arg == "" {
				arg = "it must be set"
			}
			return "", fmt.Errorf("${env:%s}: %s is not set: %s", n, n, arg)
		default:
			return "", err
		}
		b.WriteString(v)
		s = rest[end+1:]
	}
}

// splitPlaceholder splits the inside of ${env:...} into the name, the
// operator (":-", ":?" or "") and its argument.
func splitPlaceholder(s string) (name, op, arg string) {
	for _, o := range []string{":-", ":?"} {
		if n, a, ok := strings.Cut(s, o); ok {
			return n, o, a
		}
	}
	return s, "", ""
}

// Names lists the variables s reads, in order, once each (escaped $${env:
// excluded).
func Names(s string) []string {
	var out []string
	seen := map[string]bool{}
	for {
		i := strings.Index(s, "${env:")
		if i < 0 {
			return out
		}
		if i > 0 && s[i-1] == '$' {
			s = s[i+6:]
			continue
		}
		rest := s[i+6:]
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return out
		}
		n, _, _ := splitPlaceholder(rest[:end])
		if ValidName(n) && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
		s = rest[end+1:]
	}
}

// Config fills placeholders in every url, header value and body of cfg (top
// level and every scenario step), the WebSocket message and the gRPC
// request data. Errors name the field. The websocket and grpc blocks are
// copied before they change, so a copy of cfg taken earlier (to show or
// store placeholders) keeps its text.
func Config(cfg *models.TestConfig, lookup Lookup) error {
	do := func(at string, u, body *string, h map[string]string) error {
		var err error
		if *u, err = String(*u, lookup); err != nil {
			return fmt.Errorf("%surl: %w", at, err)
		}
		if *body, err = String(*body, lookup); err != nil {
			return fmt.Errorf("%sbody: %w", at, err)
		}
		for k, v := range h {
			if h[k], err = String(v, lookup); err != nil {
				return fmt.Errorf("%sheaders.%s: %w", at, k, err)
			}
		}
		return nil
	}
	if err := do("", &cfg.URL, &cfg.Body, cfg.Headers); err != nil {
		return err
	}
	if w := cfg.WebSocket; w != nil && Has(w.Message) {
		c := *w
		var err error
		if c.Message, err = String(w.Message, lookup); err != nil {
			return fmt.Errorf("websocket.message: %w", err)
		}
		cfg.WebSocket = &c
	}
	if g := cfg.GRPC; g != nil && Has(g.Data) {
		c := *g
		var err error
		if c.Data, err = String(g.Data, lookup); err != nil {
			return fmt.Errorf("grpc.data: %w", err)
		}
		cfg.GRPC = &c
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

// Uses reports whether any url, header value, body, WebSocket message or
// gRPC data of cfg holds a ${env:NAME} placeholder.
func Uses(cfg models.TestConfig) bool {
	check := func(u, body string, h map[string]string) bool {
		if Has(u) || Has(body) {
			return true
		}
		for _, v := range h {
			if Has(v) {
				return true
			}
		}
		return false
	}
	if check(cfg.URL, cfg.Body, cfg.Headers) {
		return true
	}
	if cfg.WebSocket != nil && Has(cfg.WebSocket.Message) || cfg.GRPC != nil && Has(cfg.GRPC.Data) {
		return true
	}
	if cfg.Scenario != nil {
		for _, st := range cfg.Scenario.Steps {
			if check(st.URL, st.Body, st.Headers) {
				return true
			}
		}
	}
	return false
}

// Text is the url, headers and body of a config (top level and steps),
// kept before expansion so results can show placeholders, not values.
type Text struct {
	url, body string
	headers   map[string]string
	steps     []Text
	// wsMessage and grpcData are the protocol payloads (top level only).
	wsMessage, grpcData string
	hasWS, hasGRPC      bool
}

// Save copies the text fields of cfg.
func Save(cfg models.TestConfig) Text {
	t := Text{url: cfg.URL, body: cfg.Body, headers: copyMap(cfg.Headers)}
	if cfg.WebSocket != nil {
		t.wsMessage, t.hasWS = cfg.WebSocket.Message, true
	}
	if cfg.GRPC != nil {
		t.grpcData, t.hasGRPC = cfg.GRPC.Data, true
	}
	if cfg.Scenario != nil {
		for _, st := range cfg.Scenario.Steps {
			t.steps = append(t.steps, Text{url: st.URL, body: st.Body, headers: copyMap(st.Headers)})
		}
	}
	return t
}

// Restore puts the saved text fields back into cfg (a copy for display or
// storage), so expanded values do not leave the process.
func (t Text) Restore(cfg models.TestConfig) models.TestConfig {
	cfg.URL, cfg.Body, cfg.Headers = t.url, t.body, copyMap(t.headers)
	if cfg.WebSocket != nil && t.hasWS {
		w := *cfg.WebSocket
		w.Message = t.wsMessage
		cfg.WebSocket = &w
	}
	if cfg.GRPC != nil && t.hasGRPC {
		g := *cfg.GRPC
		g.Data = t.grpcData
		cfg.GRPC = &g
	}
	if cfg.Scenario != nil {
		sc := *cfg.Scenario
		sc.Steps = append([]models.Step(nil), sc.Steps...)
		for i := range sc.Steps {
			if i < len(t.steps) {
				sc.Steps[i].URL, sc.Steps[i].Body, sc.Steps[i].Headers = t.steps[i].url, t.steps[i].body, copyMap(t.steps[i].headers)
			}
		}
		cfg.Scenario = &sc
	}
	return cfg
}

func copyMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Recorder is a Lookup that remembers the values it handed out, so text
// that may quote the filled-in config (an error about it) can be shown with
// the placeholders back in place of the values (Hide). brench serve and
// brench mcp let a caller use a variable, not read it.
type Recorder struct {
	lookup Lookup
	mu     sync.Mutex
	names  map[string]string // value -> variable name
}

// Record wraps lookup; pass r.Lookup where a Lookup goes.
func Record(lookup Lookup) *Recorder { return &Recorder{lookup: lookup, names: map[string]string{}} }

// Lookup is the wrapped lookup, remembering each value it returns.
func (r *Recorder) Lookup(name string) (string, error) {
	v, err := r.lookup(name)
	if err == nil && v != "" {
		r.mu.Lock()
		r.names[v] = name
		r.mu.Unlock()
	}
	return v, err
}

// minHidden is the shortest value Hide replaces: a one- or two-character
// value would turn every such letter of a message into a placeholder.
const minHidden = 3

// Hide replaces every value the lookup returned (longest first) with its
// ${env:NAME} placeholder.
func (r *Recorder) Hide(s string) string {
	if r == nil {
		return s
	}
	r.mu.Lock()
	vals := make([]string, 0, len(r.names))
	for v := range r.names {
		if len(v) >= minHidden {
			vals = append(vals, v)
		}
	}
	names := maps.Clone(r.names)
	r.mu.Unlock()
	sort.Slice(vals, func(i, j int) bool { return len(vals[i]) > len(vals[j]) })
	for _, v := range vals {
		s = strings.ReplaceAll(s, v, "${env:"+names[v]+"}")
	}
	return s
}

// HideErr is Hide for an error: err itself when nothing was hidden (its
// type kept for errors.As), else an error with the hidden text.
func (r *Recorder) HideErr(err error) error {
	if r == nil || err == nil {
		return err
	}
	if h := r.Hide(err.Error()); h != err.Error() {
		return errors.New(h)
	}
	return err
}
