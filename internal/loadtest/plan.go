package loadtest

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"text/template"
	"text/template/parse"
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
	// deferring: weighted mode where some step needs a value another step
	// extracts (preparedStep.needs); picks of such a step wait for it.
	deferring bool
	// once lists the steps that run once per virtual user, before the
	// others (Step.Once), in step order. Weighted picks leave them out.
	once []int

	data    *dataSource   // the run's test data (TestConfig.Data); nil without
	sources []*dataSource // every data source: data first, then the steps' own
	nChecks int           // checks of all steps (preparedStep.checkBase indexes them)
	checks  []models.CheckStat
}

// preparedStep is one request shape.
type preparedStep struct {
	name    string
	method  string
	url     string
	urlTmpl *template.Template // non-nil when the URL contains {{ }}
	host    string             // Host header override, "" for the URL's host
	// hostTmpl: a Host header with {{ }}, rendered per request (it names
	// the virtual host only; connections still go to the URL's host)
	hostTmpl *template.Template
	header   http.Header // shared by every request of this step; never mutated
	// headerTmpls holds header values that contain {{ }}; they are rendered
	// per request into a copy of header.
	headerTmpls map[string]*template.Template
	body        []byte
	bodyTmpl    *template.Template
	weight      int
	thinkTime   time.Duration // pause after the step in sequence mode
	once        bool          // Step.Once: set-up, run once per virtual user
	// mcpSession: a step that is not a once step and sends Mcp-Session-Id
	// in a scenario with once steps. A 404 to it means the MCP session
	// expired (MCP Streamable HTTP): the virtual user runs its set-up again.
	mcpSession bool

	extract   []extractor // compiled extract rules, exposed as {{.Vars.<name>}}
	extractor string      // legacy single dot path, exposed as {{.Prev.<path>}}
	bodyNeed  bool        // some rule reads the response body
	// needs lists the variables this step's templates use that other steps
	// extract (weighted mode only; see varRefs for what counts as a use).
	needs []string
	// needCookies lists cookies the jar must hold before the step runs
	// (Step.NeedsCookies; weighted mode with a cookie jar only).
	needCookies []string

	data      *dataSource     // the step's own test data (Step.Data)
	checks    []compiledCheck // TestConfig.Check, then Step.Check
	checkBase int             // index of checks[0] among all the plan's checks
	// checksTemplated: a check's contains or equals holds {{ }}.
	checksTemplated bool
}

func (st *preparedStep) needsBody() bool { return st.bodyNeed }

// mcpSessionHeader is the MCP Streamable HTTP session header.
const mcpSessionHeader = "Mcp-Session-Id"

func (st *preparedStep) templated() bool {
	return st.urlTmpl != nil || st.bodyTmpl != nil || len(st.headerTmpls) > 0 || st.hostTmpl != nil
}

// templateFuncs are the only functions templates can call: no I/O. The
// random ones are bound to each sender's own random source when it first
// renders a template (randFuncs), so --seed repeats them per worker; these
// package-level ones are only used to parse.
var templateFuncs = template.FuncMap{
	"randInt":    func(lo, hi int) int { return randInt(globalRand, lo, hi) },
	"randString": func(n int) string { return randString(globalRand, n) },
	"uuid":       func() string { return randUUID(globalRand) },
	"randItem":   func(items ...any) any { return randItem(globalRand, items) },
	"fake":       func(kind string) (string, error) { return fake(globalRand, kind) },
	"randAlpha":  func(n int) string { return randAlpha(globalRand, n) },
	"randHex":    func(n int) string { return randHex(globalRand, n) },
	"randFloat":  func(lo, hi any) (float64, error) { return randFloat(globalRand, lo, hi) },
	"upper":      strings.ToUpper,
	"lower":      strings.ToLower,
	"relpath":    relPath,
	"timestamp":  tmplTimestamp,
	"now":        tmplNow,
	"localNow":   tmplLocalNow,
	// pathescape, queryescape and raw: see urlescape.go
	"pathescape":  escapeFuncs["pathescape"],
	"queryescape": escapeFuncs["queryescape"],
	"raw":         escapeFuncs["raw"],
}

// globalRand is math/rand/v2's global source, for templates rendered
// outside a sender.
var globalRand = rand.New(globalSource{})

type globalSource struct{}

func (globalSource) Uint64() uint64 { return rand.Uint64() }

// randFuncs binds the random template functions to rng.
func randFuncs(rng *rand.Rand) template.FuncMap {
	return template.FuncMap{
		"randInt":    func(lo, hi int) int { return randInt(rng, lo, hi) },
		"randString": func(n int) string { return randString(rng, n) },
		"uuid":       func() string { return randUUID(rng) },
		"randItem":   func(items ...any) any { return randItem(rng, items) },
		"fake":       func(kind string) (string, error) { return fake(rng, kind) },
		"randAlpha":  func(n int) string { return randAlpha(rng, n) },
		"randHex":    func(n int) string { return randHex(rng, n) },
		"randFloat":  func(lo, hi any) (float64, error) { return randFloat(rng, lo, hi) },
	}
}

// randInt is a number in [lo, hi) ({{randInt 1 100}}); lo when hi <= lo.
func randInt(rng *rand.Rand, lo, hi int) int {
	if hi <= lo {
		return lo
	}
	return rng.IntN(hi-lo) + lo
}

// maxRandString bounds {{randString N}}.
const maxRandString = 4096

const randAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// randString is n letters and digits ({{randString 12}}), at most 4096.
func randString(rng *rand.Rand, n int) string {
	n = min(max(n, 0), maxRandString)
	b := make([]byte, n)
	for i := range b {
		b[i] = randAlphabet[rng.IntN(len(randAlphabet))]
	}
	return string(b)
}

// randUUID is a random (version 4) UUID drawn from rng ({{uuid}}).
func randUUID(rng *rand.Rand) string {
	var u [16]byte
	binary.LittleEndian.PutUint64(u[:8], rng.Uint64())
	binary.LittleEndian.PutUint64(u[8:], rng.Uint64())
	u[6] = u[6]&0x0f | 0x40 // version 4
	u[8] = u[8]&0x3f | 0x80 // RFC 4122 variant
	var out [36]byte
	hex.Encode(out[0:8], u[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], u[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], u[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], u[8:10])
	out[23] = '-'
	hex.Encode(out[24:], u[10:])
	return string(out[:])
}

// randItem is one of items, picked uniformly ({{randItem "a" "b" "c"}});
// "" when there are none.
//
// One list argument picks from the list ({{randItem .Vars.ids}} after an
// extract such as ids: items[*].id).
func randItem(rng *rand.Rand, items []any) any {
	if len(items) == 1 {
		switch l := items[0].(type) {
		case []string:
			if len(l) == 0 {
				return ""
			}
			return l[rng.IntN(len(l))]
		case []any:
			items = l
		}
	}
	if len(items) == 0 {
		return ""
	}
	return items[rng.IntN(len(items))]
}

// relPath is the path and query of a URL, absolute (https://host/a?b) or not
// (/a?b), without the leading slash: a step URL such as
// https://host/{{relpath .Vars.location}} follows a Location header whatever
// form the server writes it in, and keeps the step's own host. A value that
// is not set gives "<no value>", like a plain {{.Vars.x}}.
func relPath(v any) string {
	if v == nil {
		return "<no value>"
	}
	s := fmt.Sprint(v)
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		s = u.RequestURI()
		if u.Fragment != "" {
			s += "#" + u.EscapedFragment()
		}
	}
	return strings.TrimPrefix(s, "/")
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

func newPlan(cfg models.TestConfig) (*plan, error) { return newPlanData(cfg, nil) }

// newPlanData is newPlan with the data files a local run loaded.
func newPlanData(cfg models.TestConfig, sets DataSets) (*plan, error) {
	p, err := newPlanSteps(cfg)
	if err != nil {
		return nil, err
	}
	if err := p.prepareData(cfg, sets); err != nil {
		return nil, err
	}
	if err := p.prepareChecks(cfg); err != nil {
		return nil, err
	}
	if err := p.checkTemplateRefs(); err != nil {
		return nil, err
	}
	return p, nil
}

// prepareData sets up the run's and the steps' data sources.
func (p *plan) prepareData(cfg models.TestConfig, sets DataSets) error {
	if cfg.Data != nil {
		d, err := newDataSource(cfg.Data, sets, "data")
		if err != nil {
			return err
		}
		p.data = d
		p.sources = append(p.sources, d)
	}
	if !p.scenario {
		return nil
	}
	for i := range cfg.Scenario.Steps {
		sd := cfg.Scenario.Steps[i].Data
		if sd == nil {
			continue
		}
		d, err := newDataSource(sd, sets, fmt.Sprintf("scenario.steps[%d].data", i))
		if err != nil {
			return err
		}
		d.step = p.steps[i].name
		p.steps[i].data = d
		p.sources = append(p.sources, d)
	}
	return nil
}

// prepareChecks compiles every step's checks (the run's first).
func (p *plan) prepareChecks(cfg models.TestConfig) error {
	var common []compiledCheck
	for i, c := range cfg.Check {
		cc, err := compileCheck(c)
		if err != nil {
			return fmt.Errorf("check[%d]: %w", i, err)
		}
		common = append(common, cc)
	}
	for i := range p.steps {
		st := &p.steps[i]
		st.checks = append([]compiledCheck(nil), common...)
		if p.scenario {
			for j, c := range cfg.Scenario.Steps[i].Check {
				cc, err := compileCheck(c)
				if err != nil {
					return fmt.Errorf("scenario.steps[%d].check[%d]: %w", i, j, err)
				}
				st.checks = append(st.checks, cc)
			}
		}
		st.checkBase = p.nChecks
		p.nChecks += len(st.checks)
		step := ""
		if p.scenario {
			step = st.name
		}
		for _, cc := range st.checks {
			p.checks = append(p.checks, models.CheckStat{Step: step, Name: cc.name})
			st.bodyNeed = st.bodyNeed || cc.needsBody()
			st.checksTemplated = st.checksTemplated || cc.templated()
		}
	}
	return nil
}

func newPlanSteps(cfg models.TestConfig) (*plan, error) {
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
		if s.Once {
			st.once = true
			p.once = append(p.once, i)
		}
		_, sid := st.header[mcpSessionHeader]
		st.mcpSession = !s.Once && (sid || st.headerTmpls[mcpSessionHeader] != nil)
		if len(s.NeedsCookies) > 0 && !p.sequence {
			if !p.cookies {
				return nil, fmt.Errorf("scenario step %d: needsCookies needs the cookie jar: add cookies: true to the scenario", i)
			}
			for _, c := range s.NeedsCookies {
				if c = strings.TrimSpace(c); c != "" && !slices.Contains(st.needCookies, c) {
					st.needCookies = append(st.needCookies, c)
				}
			}
			p.deferring = p.deferring || len(st.needCookies) > 0
		}
		if !st.once {
			p.totalWeight += st.weight
		}
		p.steps = append(p.steps, st)
	}
	if p.totalWeight == 0 {
		return nil, fmt.Errorf("every scenario step has once: true: leave at least one step without it (once steps only set up a virtual user)")
	}
	if !p.sequence {
		p.linkNeeds()
	}
	return p, nil
}

// linkNeeds fills each step's needs: the variables its templates use plainly
// that some other step extracts. A step's own extracts are not needs (it
// would wait for itself), and a variable no step extracts is not either.
func (p *plan) linkNeeds() {
	produced := map[string]bool{}
	for i := range p.steps {
		for _, x := range p.steps[i].extract {
			produced[x.name] = true
		}
	}
	for i := range p.steps {
		st := &p.steps[i]
		own := map[string]bool{}
		for _, x := range st.extract {
			own[x.name] = true
		}
		refs := map[string]bool{}
		for _, t := range st.templates() {
			varRefs(t.Root, refs)
		}
		for name := range refs {
			if produced[name] && !own[name] {
				st.needs = append(st.needs, name)
			}
		}
		sort.Strings(st.needs)
		p.deferring = p.deferring || len(st.needs) > 0
	}
}

func (st *preparedStep) templates() []*template.Template {
	var ts []*template.Template
	for _, t := range []*template.Template{st.urlTmpl, st.bodyTmpl, st.hostTmpl} {
		if t != nil {
			ts = append(ts, t)
		}
	}
	keys := make([]string, 0, len(st.headerTmpls))
	for k := range st.headerTmpls {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ts = append(ts, st.headerTmpls[k])
	}
	return ts
}

// varRefs adds to refs the names of the .Vars.NAME fields node uses plainly.
// A use the template guards is not a need: arguments of or, and, not, and
// the conditions of if and with ({{or .Vars.x "default"}} works unset).
func varRefs(node parse.Node, refs map[string]bool) {
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return
		}
		for _, c := range n.Nodes {
			varRefs(c, refs)
		}
	case *parse.ActionNode:
		varRefs(n.Pipe, refs)
	case *parse.PipeNode:
		if n == nil {
			return
		}
		for _, c := range n.Cmds {
			varRefs(c, refs)
		}
	case *parse.CommandNode:
		if len(n.Args) > 0 {
			if id, ok := n.Args[0].(*parse.IdentifierNode); ok {
				switch id.Ident {
				case "or", "and", "not":
					return
				}
			}
		}
		for _, a := range n.Args {
			varRefs(a, refs)
		}
	case *parse.FieldNode:
		if len(n.Ident) >= 2 && n.Ident[0] == "Vars" {
			refs[n.Ident[1]] = true
		}
	case *parse.ChainNode:
		varRefs(n.Node, refs)
	case *parse.IfNode:
		varRefs(n.List, refs)
		varRefs(n.ElseList, refs)
	case *parse.WithNode:
		varRefs(n.List, refs)
		varRefs(n.ElseList, refs)
	case *parse.RangeNode:
		varRefs(n.Pipe, refs)
		varRefs(n.List, refs)
		varRefs(n.ElseList, refs)
	}
}

// ready reports whether every value step i needs is set in vars and every
// cookie it needs is in cookies (the names the virtual user's jar holds).
func (p *plan) ready(i int, vars map[string]any, cookies map[string]bool) bool {
	for _, name := range p.steps[i].needs {
		if _, ok := vars[name]; !ok {
			return false
		}
	}
	for _, name := range p.steps[i].needCookies {
		if !cookies[name] {
			return false
		}
	}
	return true
}

// pickReady returns picked if it is ready, else a step picked by weight
// among the ready ones. When none is ready (needs that form a cycle) it
// returns picked: the step runs without the value, as it always did.
func (p *plan) pickReady(rng *rand.Rand, picked int, vars map[string]any, cookies map[string]bool) int {
	if p.ready(picked, vars, cookies) {
		return picked
	}
	total := 0
	for i := range p.steps {
		if !p.steps[i].once && p.ready(i, vars, cookies) {
			total += p.steps[i].weight
		}
	}
	if total == 0 {
		return picked
	}
	r := rng.IntN(total)
	for i := range p.steps {
		if p.steps[i].once || !p.ready(i, vars, cookies) {
			continue
		}
		r -= p.steps[i].weight
		if r < 0 {
			return i
		}
	}
	return picked
}

func prepareStep(method, rawURL string, base, extra map[string]string, body, name string) (preparedStep, error) {
	st := preparedStep{method: strings.ToUpper(method), url: rawURL, header: make(http.Header)}
	if st.method == "" {
		st.method = http.MethodGet
	}
	var err error
	if st.urlTmpl, err = compileChecked("the URL", rawURL); err != nil {
		return st, err
	}
	if st.urlTmpl != nil && usesSubTemplates(st.urlTmpl) {
		return st, errURLSubTemplate
	}
	escapeURLTemplate(st.urlTmpl) // values are escaped for the path or query they stand in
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
			t, err := compileChecked("header "+http.CanonicalHeaderKey(k), v)
			if err != nil {
				return st, err
			}
			if strings.EqualFold(k, "Host") {
				st.host, st.hostTmpl = v, t
				continue
			}
			if t != nil {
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
	// Credentials in the URL (http://user:pass@host/) become the
	// Authorization header net/http would add, unless one is set: the
	// direct HTTP/1.1 path sends pre-formatted bytes and never saw the
	// header net/http adds to its own copy of the request.
	if st.urlTmpl == nil {
		if u, err := url.Parse(rawURL); err == nil && u.User != nil {
			if st.header.Get("Authorization") == "" && st.headerTmpls["Authorization"] == nil {
				pass, _ := u.User.Password()
				st.header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+pass)))
			}
			u.User = nil
			st.url = u.String()
		}
	}
	if body != "" {
		st.body = []byte(body)
		if st.bodyTmpl, err = compileChecked("the body", body); err != nil {
			return st, err
		}
		if st.header.Get("Content-Type") == "" && st.headerTmpls["Content-Type"] == nil {
			st.header.Set("Content-Type", SniffContentType(body))
		}
	}
	st.name = name
	if st.name == "" {
		st.name = st.method + " " + displayPath(rawURL)
	}
	return st, nil
}

// StepNames is the name of every scenario step of cfg as the report shows
// it: the step's name, or "METHOD path" (nil without a scenario).
func StepNames(cfg models.TestConfig) []string {
	if cfg.Scenario == nil || len(cfg.Scenario.Steps) == 0 {
		return nil
	}
	out := make([]string, len(cfg.Scenario.Steps))
	for i, s := range cfg.Scenario.Steps {
		if s.Name != "" {
			out[i] = s.Name
			continue
		}
		method := strings.ToUpper(s.Method)
		if method == "" {
			method = http.MethodGet
		}
		u := s.URL
		if u == "" {
			u = cfg.URL
		}
		out[i] = method + " " + displayPath(u)
	}
	return out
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
	last := 0
	for i := range p.steps {
		if p.steps[i].once {
			continue
		}
		last = i
		r -= p.steps[i].weight
		if r < 0 {
			return i
		}
	}
	return last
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
