package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/models"

	"gopkg.in/yaml.v3"
)

// MaxSteps is the most steps a brench scenario may have (loadtest enforces it).
const MaxSteps = 20

// FromRequest is the single-request config for r.
func FromRequest(r Request) models.TestConfig {
	cfg := models.TestConfig{
		Method:         r.Method,
		URL:            r.URL,
		Headers:        joinHeaders(r.Headers),
		Body:           r.Body,
		TimeoutSeconds: r.TimeoutSeconds,
	}
	if len(r.URLs) > 1 {
		// A globbed URL: one weighted step per URL, same request otherwise.
		seen := map[string]int{}
		var steps []models.Step
		for _, u := range r.URLs {
			name := r.Method + " " + u
			if p, err := url.Parse(u); err == nil {
				name = r.Method + " " + p.RequestURI()
			}
			seen[name]++
			if n := seen[name]; n > 1 {
				name = fmt.Sprintf("%s #%d", name, n)
			}
			steps = append(steps, models.Step{Name: name, Method: r.Method, URL: u, Headers: joinHeaders(r.Headers), Body: r.Body, Weight: 1})
		}
		cfg.URL, cfg.Headers, cfg.Body = "", nil, ""
		cfg.Scenario = &models.Scenario{Mode: models.ScenarioWeighted, Steps: steps}
	}
	return cfg
}

// joinHeaders folds repeated headers into one value, as HTTP allows
// (cookies with "; ", everything else with ", ").
func joinHeaders(hs []Header) map[string]string {
	out := map[string]string{}
	canon := map[string]string{} // lower-case name -> first spelling
	for _, h := range hs {
		k := strings.ToLower(h.Name)
		name, seen := canon[k]
		if !seen {
			canon[k] = h.Name
			out[h.Name] = h.Value
			continue
		}
		sep := ", "
		if k == "cookie" {
			sep = "; "
		}
		if out[name] == "" {
			out[name] = h.Value
		} else if h.Value != "" {
			out[name] += sep + h.Value
		}
	}
	return out
}

// Secrets replaces secret-looking values in cfg (headers such as
// Authorization, Cookie and X-API-Key, query parameters such as token or
// api_key, and password or token fields in JSON and form bodies) with
// ${env:NAME} placeholders that brench fills in from the environment when it
// loads the file. It returns the variable names used, sorted.
//
// Text that already reads ${env: is escaped to $${env: first, so it is sent
// as written.
func Secrets(cfg *models.TestConfig, redact bool) []string {
	r := &redactor{byValue: map[string]string{}, used: map[string]bool{}}
	escape := func(s string) string { return strings.ReplaceAll(s, "${env:", "$${env:") }
	do := func(u, body *string, h map[string]string) {
		*u, *body = escape(*u), escape(*body)
		for k, v := range h {
			h[k] = escape(v)
		}
		if !redact {
			return
		}
		*u = r.url(*u)
		*body = r.body(*body, h)
		for k, v := range h {
			h[k] = r.header(k, v)
		}
	}
	do(&cfg.URL, &cfg.Body, cfg.Headers)
	if cfg.Scenario != nil {
		for i := range cfg.Scenario.Steps {
			st := &cfg.Scenario.Steps[i]
			do(&st.URL, &st.Body, st.Headers)
		}
	}
	names := make([]string, 0, len(r.used))
	for n := range r.used {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

type redactor struct {
	byValue map[string]string // secret value -> env name, so a repeated token gets one variable
	used    map[string]bool
}

// placeholder returns ${env:NAME} for value, reusing the name if the same
// value was seen before and picking NAME_2, NAME_3 for different values.
func (r *redactor) placeholder(base, value string) string {
	if n, ok := r.byValue[value]; ok {
		return "${env:" + n + "}"
	}
	name := base
	for i := 2; r.used[name]; i++ {
		name = fmt.Sprintf("%s_%d", base, i)
	}
	r.used[name] = true
	r.byValue[value] = name
	return "${env:" + name + "}"
}

// envName turns a header or parameter name into an environment variable name.
func envName(s string) string { return EnvName(s) }

// EnvName turns a header, parameter or variable name into an environment
// variable name: upper case, every other character an underscore, and a
// word break in camelCase kept (adminToken -> ADMIN_TOKEN, APIKey ->
// API_KEY, X-Auth-Token -> X_AUTH_TOKEN).
func EnvName(s string) string {
	var b strings.Builder
	rs := []rune(s)
	lower := func(r rune) bool { return r >= 'a' && r <= 'z' }
	upper := func(r rune) bool { return r >= 'A' && r <= 'Z' }
	digit := func(r rune) bool { return r >= '0' && r <= '9' }
	for i, c := range rs {
		if upper(c) && i > 0 {
			prev := rs[i-1]
			next := i+1 < len(rs) && lower(rs[i+1])
			if lower(prev) || digit(prev) || (upper(prev) && next) {
				b.WriteByte('_')
			}
		}
		switch {
		case upper(c) || digit(c):
			b.WriteRune(c)
		case lower(c):
			b.WriteRune(c - 'a' + 'A')
		default:
			b.WriteByte('_')
		}
	}
	n := strings.Trim(b.String(), "_")
	if n == "" || (n[0] >= '0' && n[0] <= '9') {
		n = "SECRET_" + n
	}
	return n
}

// SensitiveHeader reports whether a header's value is a credential. It
// matches the list brench uses to keep secrets out of reports.
func SensitiveHeader(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	for _, s := range []string{"token", "secret", "key", "password", "auth", "session", "signature", "csrf", "xsrf"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

// sensitiveParam reports whether a query, form or JSON field name holds a
// credential. Stricter than headers, so ordinary data ("author", "keyword")
// is left alone.
func sensitiveParam(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "key", "sig", "pwd", "pass", "auth", "code_verifier":
		return true
	}
	for _, s := range []string{"token", "secret", "password", "passwd", "apikey", "api_key", "api-key", "signature", "credential", "session", "csrf", "xsrf"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

// varRef reports whether s is (or holds) a value chained from an earlier
// response, {{.Vars.name}}: it changes per run and is not a secret to hide.
func varRef(s string) bool { return strings.Contains(s, "{{") && strings.Contains(s, ".Vars.") }

// fallbackRe matches the recorded fallback of a weighted-mode reference,
// (or .Vars.name `recorded`); group 1 is the recorded value.
var fallbackRe = regexp.MustCompile("\\(or \\.Vars\\.[A-Za-z0-9_]+ `([^`]*)`\\)")

// fallbacks empties the recorded fallback values in s: the chained value is
// fresh, but the fallback is a recorded secret (usually spent, such as a CSRF
// token). Until the producing step has run, the request goes without it,
// and the config asks for no extra environment variables.
func (r *redactor) fallbacks(s, _ string) string {
	return fallbackRe.ReplaceAllStringFunc(s, func(m string) string {
		lit := fallbackRe.FindStringSubmatch(m)[1]
		return strings.TrimSuffix(m, "`"+lit+"`)") + "``)"
	})
}

func (r *redactor) header(name, value string) string {
	if value == "" || !SensitiveHeader(name) || hasPlaceholder(value) {
		return value
	}
	base := envName(name)
	scheme, cred, hasScheme := strings.Cut(value, " ")
	isAuth := strings.EqualFold(name, "authorization") || strings.EqualFold(name, "proxy-authorization")
	if isAuth && hasScheme && cred != "" && !strings.Contains(scheme, "=") {
		base = "TOKEN"
		switch strings.ToLower(scheme) {
		case "basic":
			base = "BASIC_AUTH"
		case "bearer":
		default:
			base = envName(scheme) + "_CREDENTIALS"
		}
		if strings.EqualFold(name, "proxy-authorization") {
			base = "PROXY_" + base
		}
	}
	if varRef(value) {
		return r.fallbacks(value, base)
	}
	if isAuth && hasScheme && cred != "" && !strings.Contains(scheme, "=") {
		return scheme + " " + r.placeholder(base, cred)
	}
	return r.placeholder(base, value)
}

// query replaces sensitive values in a raw query string (a=1&token=x),
// keeping everything else byte for byte.
func (r *redactor) query(raw string) string {
	if raw == "" {
		return raw
	}
	parts := strings.Split(raw, "&")
	for i, p := range parts {
		k, v, ok := strings.Cut(p, "=")
		if !ok || v == "" {
			continue
		}
		name, err := url.QueryUnescape(k)
		if err != nil {
			name = k
		}
		switch {
		case !sensitiveParam(name), hasPlaceholder(v):
		case varRef(v):
			parts[i] = k + "=" + r.fallbacks(v, envName(name))
		default:
			parts[i] = k + "=" + r.placeholder(envName(name), v)
		}
	}
	return strings.Join(parts, "&")
}

func (r *redactor) url(u string) string {
	u = r.userinfo(u)
	base, q, ok := strings.Cut(u, "?")
	if !ok {
		return u
	}
	frag := ""
	if i := strings.IndexByte(q, '#'); i >= 0 {
		q, frag = q[:i], q[i:]
	}
	return base + "?" + r.query(q) + frag
}

// userinfo replaces the password of a URL's user:password@ with a
// placeholder, or the whole userinfo when it has no password (a token in
// the user part: https://TOKEN@host/). A value with reserved characters
// must be percent-encoded in the variable, as it would be in the URL.
func (r *redactor) userinfo(u string) string {
	i := strings.Index(u, "://")
	if i < 0 {
		return u
	}
	rest := u[i+3:]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	at := strings.LastIndex(rest[:end], "@")
	if at < 0 {
		return u
	}
	info := rest[:at]
	if info == "" || hasPlaceholder(info) || varRef(info) {
		return u
	}
	if user, pass, ok := strings.Cut(info, ":"); ok {
		if pass == "" || hasPlaceholder(pass) {
			return u
		}
		info = user + ":" + r.placeholder("URL_PASSWORD", pass)
	} else {
		info = r.placeholder("URL_USERINFO", info)
	}
	return u[:i+3] + info + rest[at:]
}

// body redacts JSON fields and form fields with secret-looking names.
func (r *redactor) body(body string, headers map[string]string) string {
	if body == "" {
		return body
	}
	ct := ""
	for k, v := range headers {
		if strings.EqualFold(k, "content-type") {
			ct = strings.ToLower(v)
		}
	}
	trimmed := strings.TrimSpace(body)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var v any
		dec := json.NewDecoder(strings.NewReader(trimmed))
		dec.UseNumber()
		if dec.Decode(&v) == nil {
			var secrets [][2]string
			collectJSONSecrets(v, &secrets)
			for _, s := range secrets {
				quoted, _ := json.Marshal(s[1])
				ph := r.placeholder(envName(s[0]), s[1])
				body = strings.ReplaceAll(body, string(quoted), `"`+ph+`"`)
			}
			return body
		}
	}
	if strings.Contains(ct, "x-www-form-urlencoded") || (ct == "" && !strings.ContainsAny(trimmed, " \n{}<>") && strings.Contains(trimmed, "=")) {
		return r.query(body)
	}
	return body
}

func collectJSONSecrets(v any, out *[][2]string) {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if s, ok := x[k].(string); ok && s != "" && sensitiveParam(k) && !hasPlaceholder(s) && (!varRef(s) || fallbackRe.MatchString(s)) {
				*out = append(*out, [2]string{k, s})
				continue
			}
			collectJSONSecrets(x[k], out)
		}
	case []any:
		for _, e := range x {
			collectJSONSecrets(e, out)
		}
	}
}

// fileConfig is TestConfig with every field optional, in the order a person
// reads a config, so generated files show only what was set.
type fileConfig struct {
	Name              string             `yaml:"name,omitempty"`
	URL               string             `yaml:"url,omitempty"`
	Method            string             `yaml:"method,omitempty"`
	Headers           map[string]string  `yaml:"headers,omitempty"`
	Body              string             `yaml:"body,omitempty"`
	Workers           int                `yaml:"workers,omitempty"`
	RequestsPerSecond int                `yaml:"requestsPerSecond,omitempty"`
	Executor          string             `yaml:"executor,omitempty"`
	MaxInFlight       int                `yaml:"maxInFlight,omitempty"`
	MaxDialsPerSec    int                `yaml:"maxDialsPerSec,omitempty"`
	WarmupSeconds     int                `yaml:"warmupSeconds,omitempty"`
	RampUpSeconds     int                `yaml:"rampUpSeconds,omitempty"`
	DurationSeconds   int                `yaml:"durationSeconds,omitempty"`
	TimeoutSeconds    int                `yaml:"timeoutSeconds,omitempty"`
	Assertions        *models.Assertions `yaml:"assertions,omitempty"`
	Check             []models.Check     `yaml:"check,omitempty"`
	Scenario          *models.Scenario   `yaml:"scenario,omitempty"`
}

// YAML renders cfg as a brench config file, preceded by comment lines
// (each line of header gets a "# " prefix).
func YAML(cfg models.TestConfig, header string) ([]byte, error) {
	fc := fileConfig{
		Name: cfg.Name, URL: cfg.URL, Method: cfg.Method, Headers: cfg.Headers, Body: cfg.Body,
		Workers: cfg.Workers, RequestsPerSecond: cfg.RequestsPerSecond, Executor: cfg.Executor,
		MaxInFlight: cfg.MaxInFlight, MaxDialsPerSec: cfg.MaxDialsPerSec, WarmupSeconds: cfg.WarmupSeconds,
		RampUpSeconds: cfg.RampUpSeconds, DurationSeconds: cfg.DurationSeconds, TimeoutSeconds: cfg.TimeoutSeconds,
		Assertions: cfg.Assertions, Check: cfg.Check, Scenario: cfg.Scenario,
	}
	if len(fc.Headers) == 0 {
		fc.Headers = nil
	}
	var buf bytes.Buffer
	for _, line := range strings.Split(strings.TrimRight(header, "\n"), "\n") {
		if header == "" {
			break
		}
		if line == "" {
			buf.WriteString("#\n")
		} else {
			buf.WriteString("# " + line + "\n")
		}
	}
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(fc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EnvNote is the line that tells a user which variables to set.
func EnvNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "secrets were replaced with ${env:NAME} placeholders; set " + strings.Join(names, ", ") + " before running the config (or pass --show-secrets to keep them)"
}
