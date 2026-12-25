// Package envexpand fills ${env:NAME} placeholders in run configs. The CLI
// fills them from the whole environment; brench serve and brench mcp only
// when their operator opts in, and only for an allowlist of names, so a
// remote caller cannot read arbitrary environment variables.
package envexpand

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// Lookup returns the value for a variable name, or an error that says why
// it cannot be used.
type Lookup func(name string) (string, error)

// FromEnv looks names up with getenv; unset or empty is an error, so a
// missing secret fails before any load is sent.
func FromEnv(getenv func(string) string) Lookup {
	return func(name string) (string, error) {
		v := getenv(name)
		if v == "" {
			return "", fmt.Errorf("${env:%s} is used but the environment variable %s is not set (or is empty): set it before running", name, name)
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
// literal ${env:.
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
		n := rest[:end]
		if !ValidName(n) {
			return "", fmt.Errorf("${env:%s}: %q is not a valid environment variable name", n, n)
		}
		v, err := lookup(n)
		if err != nil {
			return "", err
		}
		b.WriteString(v)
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
