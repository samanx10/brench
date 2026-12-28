package loadtest

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Response checks (TestConfig.Check, Step.Check). Each is compiled once at
// Start; per request a step's checks read the status, a header, the body
// (decoded as JSON at most once, shared with extract) and the latency, and
// the sender hands a pass or fail per check to the recorder, which counts
// them per shard like status codes.

type checkSubject uint8

const (
	checkStatus checkSubject = iota
	checkHeader
	checkJSON
	checkBody
	checkLatency
)

// statusRange is one inclusive range of accepted status codes.
type statusRange struct{ lo, hi int }

type compiledCheck struct {
	name    string
	subject checkSubject
	status  []statusRange
	header  string // canonical
	path    []string
	// Conditions (header, json, body).
	contains, notContains string
	hasContains, hasNot   bool
	containsB, notB       []byte
	re, notRe             *regexp.Regexp
	equals                string
	hasEquals             bool
	exists                *bool
	lt, lte, gt, gte      *float64
	maxLatency            time.Duration
	// containsTmpl, notTmpl and equalsTmpl render contains, notContains
	// and equals per request when they hold {{ }} ({{.Data.username}},
	// {{.Vars.id}}).
	containsTmpl, notTmpl, equalsTmpl *template.Template
}

func (c *compiledCheck) templated() bool {
	return c.containsTmpl != nil || c.notTmpl != nil || c.equalsTmpl != nil
}

func (c *compiledCheck) needsBody() bool { return c.subject == checkJSON || c.subject == checkBody }

// parseStatusSpec reads "200", "2xx", "200,201", "200-299".
func parseStatusSpec(s string) ([]statusRange, error) {
	var out []statusRange
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '|' }) {
		p := strings.ToLower(strings.TrimSpace(part))
		switch {
		case len(p) == 3 && p[1:] == "xx" && p[0] >= '1' && p[0] <= '5':
			d := int(p[0]-'0') * 100
			out = append(out, statusRange{d, d + 99})
		case strings.Contains(p, "-"):
			a, b, _ := strings.Cut(p, "-")
			lo, err1 := strconv.Atoi(a)
			hi, err2 := strconv.Atoi(b)
			if err1 != nil || err2 != nil || lo > hi || lo < 100 || hi > 599 {
				return nil, fmt.Errorf("status range %q: want two codes such as 200-299", part)
			}
			out = append(out, statusRange{lo, hi})
		default:
			n, err := strconv.Atoi(p)
			if err != nil || n < 100 || n > 599 {
				return nil, fmt.Errorf("status %q: want a code (200), a class (2xx), a list (200,201) or a range (200-299)", part)
			}
			out = append(out, statusRange{n, n})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("status is empty")
	}
	return out, nil
}

// compileCheck validates and compiles one check.
func compileCheck(c models.Check) (compiledCheck, error) {
	cc := compiledCheck{}
	subjects := 0
	if c.Status != "" {
		subjects++
	}
	if c.Header != "" {
		subjects++
	}
	if c.JSON != "" {
		subjects++
	}
	if c.MaxMs != 0 {
		subjects++
	}
	conds := c.Contains != "" || c.NotContains != "" || c.Matches != "" || c.NotMatches != "" || c.Equals != nil || c.Exists != nil || c.LT != nil || c.LTE != nil || c.GT != nil || c.GTE != nil
	if subjects > 1 {
		return cc, errors.New("a check tests one thing: use one of status, header, json or maxMs per check (write several checks)")
	}
	switch {
	case c.Status != "":
		if conds {
			return cc, errors.New("a status check takes no other condition: write status: 200, 2xx, 200,201 or 200-299")
		}
		r, err := parseStatusSpec(string(c.Status))
		if err != nil {
			return cc, err
		}
		cc.subject, cc.status = checkStatus, r
		cc.name = "status is " + strings.Join(strings.Fields(strings.ReplaceAll(string(c.Status), ",", " ")), " or ")
	case c.MaxMs != 0:
		if conds {
			return cc, errors.New("a maxMs check takes no other condition")
		}
		if c.MaxMs < 0 {
			return cc, fmt.Errorf("maxMs is %v: use a positive number of milliseconds", c.MaxMs)
		}
		cc.subject = checkLatency
		cc.maxLatency = time.Duration(c.MaxMs * float64(time.Millisecond))
		cc.name = "latency under " + strconv.FormatFloat(c.MaxMs, 'f', -1, 64) + "ms"
	case c.Header != "":
		cc.subject, cc.header = checkHeader, http.CanonicalHeaderKey(strings.TrimSpace(c.Header))
		cc.name = "header " + cc.header
		if c.LT != nil || c.LTE != nil || c.GT != nil || c.GTE != nil {
			return cc, errors.New("number comparisons (lt, lte, gt, gte) apply to json checks")
		}
	case c.JSON != "":
		x, err := parseExtract("check", c.JSON)
		if err != nil || x.kind != extractJSON {
			return cc, fmt.Errorf("json path %q: want a path such as data.id or items.0.price", c.JSON)
		}
		if x.multi {
			// lookupPath reads one value: a * segment never matched, so the
			// check always failed (and exists: false always passed).
			return cc, fmt.Errorf("json path %q: a check reads one value, so * is not allowed (it is for extract lists): write a position such as items.0.id", c.JSON)
		}
		cc.subject, cc.path = checkJSON, x.path
		cc.name = "json " + strings.TrimPrefix(c.JSON, ".")
	default:
		if c.Contains == "" && c.NotContains == "" && c.Matches == "" && c.NotMatches == "" {
			if conds {
				return cc, errors.New("equals, exists and number comparisons need a subject: add header: NAME or json: PATH")
			}
			return cc, errors.New("an empty check: give status, header, json, contains, notContains, matches, notMatches or maxMs")
		}
		if c.Equals != nil || c.Exists != nil || c.LT != nil || c.LTE != nil || c.GT != nil || c.GTE != nil {
			return cc, errors.New("a body check takes contains, notContains, matches or notMatches; equals, exists and number comparisons need a header or json check")
		}
		cc.subject = checkBody
		cc.name = "body"
	}
	var parts []string
	if c.Contains != "" {
		cc.contains, cc.hasContains, cc.containsB = c.Contains, true, []byte(c.Contains)
		cc.containsTmpl = compileTemplate("check", c.Contains)
		parts = append(parts, fmt.Sprintf("contains %q", c.Contains))
	}
	if c.NotContains != "" {
		cc.notContains, cc.hasNot, cc.notB = c.NotContains, true, []byte(c.NotContains)
		cc.notTmpl = compileTemplate("check", c.NotContains)
		parts = append(parts, fmt.Sprintf("does not contain %q", c.NotContains))
	}
	if c.Matches != "" {
		re, err := regexp.Compile(c.Matches)
		if err != nil {
			return cc, fmt.Errorf("matches: bad regular expression: %v", err)
		}
		cc.re = re
		parts = append(parts, "matches /"+c.Matches+"/")
	}
	if c.NotMatches != "" {
		re, err := regexp.Compile(c.NotMatches)
		if err != nil {
			return cc, fmt.Errorf("notMatches: bad regular expression: %v", err)
		}
		cc.notRe = re
		parts = append(parts, "does not match /"+c.NotMatches+"/")
	}
	if c.Equals != nil {
		cc.equals, cc.hasEquals = string(*c.Equals), true
		cc.equalsTmpl = compileTemplate("check", cc.equals)
		parts = append(parts, fmt.Sprintf("is %q", cc.equals))
	}
	if c.Exists != nil {
		cc.exists = c.Exists
		if *c.Exists {
			parts = append(parts, "exists")
		} else {
			parts = append(parts, "is absent")
		}
	}
	for _, n := range []struct {
		p  *float64
		op string
		to **float64
	}{{c.LT, "<", &cc.lt}, {c.LTE, "<=", &cc.lte}, {c.GT, ">", &cc.gt}, {c.GTE, ">=", &cc.gte}} {
		if n.p != nil {
			*n.to = n.p
			parts = append(parts, n.op+" "+strconv.FormatFloat(*n.p, 'f', -1, 64))
		}
	}
	if (cc.subject == checkHeader || cc.subject == checkJSON) && len(parts) == 0 {
		t := true
		cc.exists = &t
		parts = append(parts, "exists")
	}
	if len(parts) > 0 {
		cc.name += " " + strings.Join(parts, " and ")
	}
	if c.Name != "" {
		cc.name = c.Name
	}
	return cc, nil
}

// validateChecks checks the run's and every step's checks.
func validateChecks(c models.TestConfig) error {
	for i, ch := range c.Check {
		if _, err := compileCheck(ch); err != nil {
			return fmt.Errorf("check[%d]: %w", i, err)
		}
	}
	if c.Scenario != nil {
		for i, st := range c.Scenario.Steps {
			for j, ch := range st.Check {
				if _, err := compileCheck(ch); err != nil {
					return fmt.Errorf("scenario.steps[%d].check[%d]: %w", i, j, err)
				}
			}
		}
	}
	if (len(c.Check) > 0 || hasStepChecks(c)) && protocolName(c) != "" {
		return errors.New("check applies to HTTP responses; WebSocket runs use websocket.expect")
	}
	return nil
}

func hasStepChecks(c models.TestConfig) bool {
	if c.Scenario == nil {
		return false
	}
	for _, st := range c.Scenario.Steps {
		if len(st.Check) > 0 {
			return true
		}
	}
	return false
}

// checkInput is what a request gave the checks to look at.
type checkInput struct {
	failed  bool // no response (network error, timeout)
	status  int
	header  http.Header
	body    []byte
	json    *jsonCache
	latency time.Duration
	// render fills a templated contains or equals (nil: use them as
	// written); ok is false when the template failed while it ran.
	render func(t *template.Template, raw string) (string, bool)
	// cut: the body was longer than MaxResponseBodyBytes and holds only
	// its first part.
	cut bool
	// tmplFailed is set by fill when a check's template failed; the check
	// then fails (the caller resets it per check).
	tmplFailed bool
}

// fill renders a check's template; a template that fails while it runs
// (index out of range, a nil value) fails the check: comparing its raw
// text would let a notContains pass.
func (in *checkInput) fill(t *template.Template, raw string) (string, bool) {
	out, ok := in.render(t, raw)
	if !ok {
		in.tmplFailed = true
	}
	return out, ok
}

// Why a check failed, besides its condition (models.CheckStat.Cut,
// TemplateErrors).
const (
	checkWhyNone uint8 = iota
	checkWhyCut
	checkWhyTemplate
)

// evalWhy is eval plus the reason a failed check counts under.
func (c *compiledCheck) evalWhy(in *checkInput) (bool, uint8) {
	in.tmplFailed = false
	if c.eval(in) {
		return true, checkWhyNone
	}
	switch {
	case in.tmplFailed:
		return false, checkWhyTemplate
	case in.cut && !in.failed && c.needsBody():
		return false, checkWhyCut
	}
	return false, checkWhyNone
}

// eval reports whether the check passes on in.
func (c *compiledCheck) eval(in *checkInput) bool {
	if in.failed {
		return false
	}
	switch c.subject {
	case checkStatus:
		for _, r := range c.status {
			if in.status >= r.lo && in.status <= r.hi {
				return true
			}
		}
		return false
	case checkLatency:
		return in.latency <= c.maxLatency
	case checkBody:
		if in.render != nil && (c.containsTmpl != nil || c.notTmpl != nil) {
			if c.containsTmpl != nil {
				want, ok := in.fill(c.containsTmpl, c.contains)
				if !ok || !bytes.Contains(in.body, []byte(want)) {
					return false
				}
			}
			if c.notTmpl != nil {
				not, ok := in.fill(c.notTmpl, c.notContains)
				if !ok || bytes.Contains(in.body, []byte(not)) {
					return false
				}
			}
			cp := *c
			cp.hasContains = cp.hasContains && c.containsTmpl == nil
			cp.hasNot = cp.hasNot && c.notTmpl == nil
			return cp.text(in.body)
		}
		return c.text(in.body)
	case checkHeader:
		vals := in.header.Values(c.header)
		if c.exists != nil && !*c.exists {
			return len(vals) == 0
		}
		if len(vals) == 0 {
			return false
		}
		return c.textString(strings.Join(vals, ", "), in)
	case checkJSON:
		v, ok := in.json.get()
		var val any
		found := false
		if ok {
			val, found = lookupPath(v, c.path)
		}
		if c.exists != nil && !*c.exists {
			return !found
		}
		if !found {
			return false
		}
		s := jsonString(val)
		if !c.textString(s, in) {
			return false
		}
		if c.lt != nil || c.lte != nil || c.gt != nil || c.gte != nil {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return false
			}
			if c.lt != nil && !(f < *c.lt) || c.lte != nil && !(f <= *c.lte) || c.gt != nil && !(f > *c.gt) || c.gte != nil && !(f >= *c.gte) {
				return false
			}
		}
		return true
	}
	return false
}

// text applies contains, notContains, matches and equals to b.
func (c *compiledCheck) text(b []byte) bool {
	if c.hasContains && !bytes.Contains(b, c.containsB) {
		return false
	}
	if c.hasNot && bytes.Contains(b, c.notB) {
		return false
	}
	if c.re != nil && !c.re.Match(b) {
		return false
	}
	if c.notRe != nil && c.notRe.Match(b) {
		return false
	}
	return true
}

func (c *compiledCheck) textString(s string, in *checkInput) bool {
	contains, notContains, equals := c.contains, c.notContains, c.equals
	if in.render != nil {
		var ok bool
		for _, f := range []struct {
			t   *template.Template
			out *string
		}{{c.containsTmpl, &contains}, {c.notTmpl, &notContains}, {c.equalsTmpl, &equals}} {
			if f.t == nil {
				continue
			}
			if *f.out, ok = in.fill(f.t, *f.out); !ok {
				return false
			}
		}
	}
	if c.hasContains && !strings.Contains(s, contains) {
		return false
	}
	if c.hasNot && strings.Contains(s, notContains) {
		return false
	}
	if c.re != nil && !c.re.MatchString(s) {
		return false
	}
	if c.notRe != nil && c.notRe.MatchString(s) {
		return false
	}
	if c.hasEquals && s != equals {
		return false
	}
	return true
}

// ParseCheckFlag reads a --check value: KEY=VALUE with KEY status,
// contains, not-contains, matches, not-matches, header (NAME, or NAME~TEXT for contains),
// json (PATH, or PATH=VALUE for equals) or max-ms.
func ParseCheckFlag(s string) (models.Check, error) {
	k, v, ok := strings.Cut(s, "=")
	if !ok || strings.TrimSpace(v) == "" {
		return models.Check{}, fmt.Errorf("--check %q: want KEY=VALUE, such as status=200, contains=welcome, json=data.id or max-ms=500", s)
	}
	var c models.Check
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "status":
		c.Status = models.Text(v)
	case "contains", "body":
		c.Contains = v
	case "not-contains", "notcontains":
		c.NotContains = v
	case "matches", "regex":
		c.Matches = v
	case "not-matches", "notmatches":
		c.NotMatches = v
	case "header":
		name, text, has := strings.Cut(v, "~")
		c.Header = name
		if has {
			c.Contains = text
		}
	case "json":
		path, eq, has := strings.Cut(v, "=")
		c.JSON = path
		if has {
			// json=PATH= wants the empty string; json=PATH is exists.
			e := models.Text(eq)
			c.Equals = &e
		}
	case "max-ms", "maxms", "latency":
		f, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "ms"), 64)
		if err != nil || f <= 0 {
			return c, fmt.Errorf("--check %q: max-ms wants a positive number of milliseconds", s)
		}
		c.MaxMs = f
	default:
		return c, fmt.Errorf("--check %q: unknown key %q (use status, contains, not-contains, matches, not-matches, header, json or max-ms)", s, k)
	}
	if _, err := compileCheck(c); err != nil {
		return c, fmt.Errorf("--check %q: %w", s, err)
	}
	return c, nil
}

// jsonCache decodes a response body once, for extract and checks together.
type jsonCache struct {
	body []byte
	done bool
	v    any
	ok   bool
}

func (j *jsonCache) reset(body []byte) { *j = jsonCache{body: body} }

func (j *jsonCache) get() (any, bool) {
	if !j.done {
		j.v, j.ok = decodeJSON(j.body)
		j.done = true
	}
	return j.v, j.ok
}
