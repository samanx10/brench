package loadtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"text/template"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// plan is the request side of a run, prepared once at Start: URLs parsed,
// headers canonicalised, templates compiled. Senders only read it.
type plan struct {
	steps       []preparedStep
	sequence    bool // run every step in order per iteration (else pick one by weight)
	totalWeight int
	scenario    bool // steps came from a scenario (per-step stats are reported)
	cookies     bool // each sender keeps a cookie jar (reset per iteration in sequence mode)
}

// preparedStep is one request shape.
type preparedStep struct {
	name    string
	method  string
	url     string
	urlTmpl *template.Template // non-nil when the URL contains {{ }}
	host    string             // Host header override, "" for the URL's host
	header  http.Header        // shared by every request of this step; never mutated
	// headerTmpls holds header values that contain {{ }}; they are rendered
	// per request into a copy of header.
	headerTmpls map[string]*template.Template
	body        []byte
	bodyTmpl    *template.Template
	weight      int
	thinkTime   time.Duration // pause after the step in sequence mode

	extract   []extractor // compiled extract rules, exposed as {{.Vars.<name>}}
	extractor string      // legacy single dot path, exposed as {{.Prev.<path>}}
	bodyNeed  bool        // some rule reads the response body
}

func (st *preparedStep) needsBody() bool { return st.bodyNeed }

func (st *preparedStep) templated() bool {
	return st.urlTmpl != nil || st.bodyTmpl != nil || len(st.headerTmpls) > 0
}

// templateFuncs are the only functions templates can call: no I/O.
var templateFuncs = template.FuncMap{
	"randInt": func(lo, hi int) int {
		if hi <= lo {
			return lo
		}
		return rand.IntN(hi-lo) + lo
	},
	"upper": strings.ToUpper,
	"lower": strings.ToLower,
}

// compileTemplate returns nil when s has no template actions. Text that looks
// like a template but does not parse is sent as-is, which is what older
// versions did and what a JSON body with literal braces needs.
func compileTemplate(name, s string) *template.Template {
	if !strings.Contains(s, "{{") {
		return nil
	}
	t, err := template.New(name).Funcs(templateFuncs).Parse(s)
	if err != nil {
		return nil
	}
	return t
}

func newPlan(cfg models.TestConfig) (*plan, error) {
	p := &plan{}
	if cfg.Scenario == nil || len(cfg.Scenario.Steps) == 0 {
		st, err := prepareStep(cfg.Method, cfg.URL, cfg.Headers, nil, cfg.Body, "")
		if err != nil {
			return nil, err
		}
		st.weight = 1
		p.steps = []preparedStep{st}
		p.totalWeight = 1
		return p, nil
	}
	p.scenario = true
	p.sequence = cfg.Scenario.Mode == models.ScenarioSequence
	p.cookies = cfg.Scenario.Cookies
	for i, s := range cfg.Scenario.Steps {
		method := s.Method
		if method == "" {
			method = http.MethodGet
		}
		u := s.URL
		if u == "" {
			u = cfg.URL
		}
		body := s.Body
		if body == "" && s.Method == "" { // a step without its own method inherits the run's body
			body = cfg.Body
		}
		st, err := prepareStep(method, u, cfg.Headers, s.Headers, body, s.Name)
		if err != nil {
			return nil, fmt.Errorf("scenario step %d: %w", i, err)
		}
		st.weight = max(1, s.Weight)
		st.extractor = s.Extractor
		names := make([]string, 0, len(s.Extract))
		for name := range s.Extract {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			x, err := parseExtract(name, s.Extract[name])
			if err != nil {
				return nil, fmt.Errorf("scenario step %d: %w", i, err)
			}
			st.extract = append(st.extract, x)
			st.bodyNeed = st.bodyNeed || x.needsBody()
		}
		st.bodyNeed = st.bodyNeed || st.extractor != ""
		st.thinkTime = time.Duration(s.ThinkTimeMs) * time.Millisecond
		p.totalWeight += st.weight
		p.steps = append(p.steps, st)
	}
	return p, nil
}

func prepareStep(method, rawURL string, base, extra map[string]string, body, name string) (preparedStep, error) {
	st := preparedStep{method: strings.ToUpper(method), url: rawURL, header: make(http.Header)}
	if st.method == "" {
		st.method = http.MethodGet
	}
	st.urlTmpl = compileTemplate("url", rawURL)
	if st.urlTmpl == nil {
		if _, err := url.Parse(rawURL); err != nil {
			return st, fmt.Errorf("invalid URL: %w", err)
		}
	}
	for _, hs := range []map[string]string{base, extra} {
		for k, v := range hs {
			if strings.TrimSpace(k) == "" {
				continue
			}
			if strings.EqualFold(k, "Host") {
				st.host = v
				continue
			}
			if t := compileTemplate("header", v); t != nil {
				if st.headerTmpls == nil {
					st.headerTmpls = make(map[string]*template.Template)
				}
				st.headerTmpls[http.CanonicalHeaderKey(k)] = t
				continue
			}
			st.header.Set(k, v)
		}
	}
	if st.header.Get("User-Agent") == "" && st.headerTmpls["User-Agent"] == nil {
		st.header.Set("User-Agent", UserAgent())
	}
	if body != "" {
		st.body = []byte(body)
		st.bodyTmpl = compileTemplate("body", body)
		if st.header.Get("Content-Type") == "" && st.headerTmpls["Content-Type"] == nil {
			st.header.Set("Content-Type", "application/json")
		}
	}
	st.name = name
	if st.name == "" {
		st.name = st.method + " " + displayPath(rawURL)
	}
	return st, nil
}

// displayPath is the path part of a URL for default step names.
func displayPath(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		if u.Path == "" {
			return "/"
		}
		return u.Path
	}
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			rest = rest[j:]
			if q := strings.IndexByte(rest, '?'); q >= 0 {
				rest = rest[:q]
			}
			return rest
		}
		return "/"
	}
	return raw
}

// pick returns a step index by weight.
func (p *plan) pick(rng *rand.Rand) int {
	if len(p.steps) == 1 {
		return 0
	}
	r := rng.IntN(p.totalWeight)
	for i := range p.steps {
		r -= p.steps[i].weight
		if r < 0 {
			return i
		}
	}
	return len(p.steps) - 1
}

// stepNames lists step names for per-step stats; nil for single-URL runs.
func (p *plan) stepNames() []string {
	if !p.scenario {
		return nil
	}
	names := make([]string, len(p.steps))
	for i := range p.steps {
		names[i] = p.steps[i].name
	}
	return names
}

// lookupJSON resolves a dot path ("data.token", ".id") in a decoded JSON value.
func lookupJSON(v any, path string) (any, bool) {
	path = strings.TrimPrefix(path, ".")
	if path == "" {
		return nil, false
	}
	for _, part := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[part]; !ok || v == nil {
			return nil, false
		}
	}
	return v, true
}

// decodeJSON decodes a response body, keeping numbers as written so that an
// extracted id of 12345678901234 renders unchanged in the next request.
func decodeJSON(body []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// jsonString renders an extracted value for templates: strings and numbers as
// they are, objects and arrays as compact JSON.
func jsonString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	b, _ := json.Marshal(v)
	return string(b)
}
