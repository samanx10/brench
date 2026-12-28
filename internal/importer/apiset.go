package importer

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// This file is the part the .http, Postman and Bruno imports share: a list of
// requests whose text still holds {{name}} variables, the variables' values,
// and the step that turns them into a brench config.
//
// Safety rules, the same as the HAR and OpenAPI imports:
//   - the scheme, host and port are always written out: a request whose host
//     would come from a template or an ${env:} placeholder is skipped;
//   - values from a private environment file never reach the output: they
//     become ${env:NAME} placeholders (also with --show-secrets);
//   - secret-looking values (Authorization, token and password fields) become
//     placeholders unless the user asks to keep them.

// apiRequest is one request read from a collection, with its variables as
// written ({{name}}).
type apiRequest struct {
	Name    string
	Method  string
	URL     string
	Headers []Header
	Body    string
	// BodyKind says how the body's variables are filled in: "" (as text),
	// "form" (an x-www-form-urlencoded body: values are query-escaped) or
	// "literal" (sent as written, no variables).
	BodyKind string
	// Form is a "form" body's fields, name and value as written (not
	// escaped): a value may hold & or =. Without it Body is split at & and =.
	Form [][2]string
	// BodyParts, when set, is the body instead of Body: pieces whose
	// variables are filled in, and literal pieces sent as they are (files
	// inside a multipart body).
	BodyParts []bodyPart
	// Sets maps a variable this request's response sets (a response handler
	// or test script the import could read) to where in the response it
	// comes from, in extract syntax (data.token, header:X-Id).
	Sets map[string]string
	// Status is the status a script asserts ("" for none).
	Status string
	// PlainBasic: the Authorization header is "Basic user:password" (or
	// "Basic user password") as the .http clients write it; they encode it,
	// so the import does too.
	PlainBasic bool
	// Checks are the other assertions a script makes that brench can check.
	Checks []models.Check
	// Skip, when not empty, is why the request cannot be imported.
	Skip string
	// Where names the request in messages ("request 3 (login)").
	Where string
}

// bodyPart is a piece of a body built from several sources.
type bodyPart struct {
	Text    string
	Literal bool // sent as written: no variables filled in
}

// APIOptions controls the conversion shared by the http, postman and bruno
// imports.
type APIOptions struct {
	Weighted bool // a weighted mix (weight 1 each) instead of a sequence
	MaxSteps int  // 0 = MaxSteps
	// ShowSecrets keeps secret-looking values that are written in the file
	// itself. Values from a private environment are placeholders always.
	ShowSecrets bool
}

// APIResult is an import of a .http file, a Postman collection or a Bruno
// collection.
type APIResult struct {
	Config  models.TestConfig
	Skipped []Skipped
	// Notes are things the user should know (a variable without a value
	// became a placeholder, an option was ignored).
	Notes []string
	// Unsupported lists what was in the file but could not be imported:
	// scripts, response handlers, auth types. Never empty silently.
	Unsupported []string
	// Chained are the values one request's response hands to later ones.
	Chained []Correlation
	// Env lists the ${env:NAME} variables the config needs, sorted.
	Env []string
}

// varSet holds the variables of one import, in the order they are looked up:
// chained values (set by an earlier request's response), then values.
type varSet struct {
	values map[string]string // name -> value, which may hold {{refs}}
	// private names values from a private environment file: never written
	// out, always ${env:NAME}.
	private map[string]bool
	// dynamic translates a format's built-in variable ({{$guid}},
	// {{$randomInt 1 9}}) into a brench template. ok false means brench has
	// no equivalent.
	dynamic func(expr string) (out string, ok bool)
	// envHint is added to the note about variables without a value (which
	// environments exist).
	envHint string
}

// tmplLit makes literal text safe inside a brench template field: "{{"
// would start a template and "${env:" a placeholder.
func tmplLit(s string) string {
	s = strings.ReplaceAll(s, "${env:", "$${env:")
	if strings.Contains(s, "{{") {
		s = strings.ReplaceAll(s, "{{", "{{\"{{\"}}")
	}
	return s
}

// placeholderRe finds ${env:NAME} placeholders that are not escaped as $${env:.
var placeholderRe = regexp.MustCompile(`(^|[^$])\$\{env:([A-Za-z_][A-Za-z0-9_]*)\}`)

// hasPlaceholder reports whether s holds an ${env:NAME} placeholder.
func hasPlaceholder(s string) bool { return placeholderRe.MatchString(s) }

// apiBuild turns requests into a config: a single request becomes a plain
// run config, several a scenario.
func apiBuild(reqs []apiRequest, vs *varSet, o APIOptions) (APIResult, error) {
	var res APIResult
	if o.MaxSteps <= 0 {
		o.MaxSteps = MaxSteps
	}
	// Which variables an earlier request's response sets, and which request.
	producer := map[string]int{}
	for i, r := range reqs {
		if r.Skip != "" {
			continue
		}
		for name := range r.Sets {
			if _, ok := producer[name]; !ok {
				producer[name] = i
			}
		}
	}
	used := map[string]bool{}
	ident := map[string]string{}
	names := make([]string, 0, len(producer))
	for n := range producer {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		ident[n] = varFor(n, used)
	}

	rs := &resolver{vs: vs, ident: ident, producer: producer, placeholders: map[string]bool{}, missing: map[string]bool{}}
	chains := map[string]*Correlation{}
	var steps []models.Step
	var kept []int // index into reqs of every step
	for i, r := range reqs {
		if r.Skip != "" {
			res.Skipped = append(res.Skipped, Skipped{r.Where, r.Skip})
			continue
		}
		if len(steps) == o.MaxSteps {
			res.Skipped = append(res.Skipped, Skipped{r.Where, fmt.Sprintf("over the %d-step scenario limit (--max-steps)", o.MaxSteps)})
			continue
		}
		st, err := rs.step(r, i, len(steps))
		if err != nil {
			res.Skipped = append(res.Skipped, Skipped{r.Where, err.Error()})
			continue
		}
		for name, spec := range r.Sets {
			if producer[name] != i {
				continue // an earlier request already sets it
			}
			if st.Extract == nil {
				st.Extract = map[string]string{}
			}
			st.Extract[ident[name]] = spec
			chains[name] = &Correlation{Var: ident[name], Spec: spec, From: len(steps)}
		}
		if r.Status != "" {
			st.Check = append(st.Check, models.Check{Status: models.Text(r.Status)})
		}
		st.Check = append(st.Check, r.Checks...)
		steps = append(steps, st)
		kept = append(kept, i)
	}
	if len(steps) == 0 {
		msg := fmt.Sprintf("no requests left to import (%d in the file, each skipped for the reason listed)", len(reqs))
		if vs.envHint != "" && len(rs.missing) > 0 {
			msg += "; pick an environment with --env (" + vs.envHint + ")"
		}
		return res, fmt.Errorf("%s", msg)
	}
	// Uses of chained values, now that steps are numbered.
	for _, u := range rs.uses {
		c := chains[u.name]
		if c == nil {
			continue
		}
		label := fmt.Sprintf("step %d %s", u.step+1, u.where)
		if len(c.Uses) == 0 || c.Uses[len(c.Uses)-1] != label {
			c.Uses = append(c.Uses, label)
		}
	}
	for _, n := range names {
		if c := chains[n]; c != nil && len(c.Uses) > 0 {
			res.Chained = append(res.Chained, *c)
		}
	}
	sort.Slice(res.Chained, func(a, b int) bool { return res.Chained[a].From < res.Chained[b].From })
	// A value set but never used still gets its extract (harmless); one used
	// but never set by an earlier request was looked up as a variable.

	res.Notes = append(res.Notes, rs.notes...)
	if len(rs.missing) > 0 {
		var miss []string
		for n := range rs.missing {
			miss = append(miss, "{{"+n+"}}")
		}
		sort.Strings(miss)
		note := fmt.Sprintf("%s %s no value in the file", strings.Join(miss, ", "), plural3(len(miss), "has", "have"))
		if vs.envHint != "" {
			note += " or the environment (" + vs.envHint + ")"
		}
		note += ": " + plural3(len(miss), "it became an ${env:NAME} placeholder", "they became ${env:NAME} placeholders")
		res.Notes = append(res.Notes, note)
	}

	var cfg models.TestConfig
	if len(steps) == 1 && len(reqs) == 1 {
		st := steps[0]
		cfg = models.TestConfig{Method: st.Method, URL: st.URL, Headers: st.Headers, Body: st.Body, Check: st.Check}
		if len(st.Extract) > 0 {
			res.Notes = append(res.Notes, "a single request: its response values are not used by anything, so they are not extracted")
		}
	} else {
		mode := models.ScenarioSequence
		if o.Weighted {
			mode = models.ScenarioWeighted
			for i := range steps {
				steps[i].Weight = 1
			}
		}
		cfg.Scenario = &models.Scenario{Mode: mode, Steps: steps}
	}
	SecretsPlaced(&cfg, !o.ShowSecrets)
	res.Env = PlaceholderNames(&cfg)
	res.Config = cfg
	_ = kept
	return res, nil
}

func plural3(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// resolver fills in {{name}} references.
type resolver struct {
	vs           *varSet
	ident        map[string]string // chained variable -> brench variable
	producer     map[string]int    // chained variable -> index of the request that sets it
	placeholders map[string]bool
	missing      map[string]bool
	uses         []chainUse
	notes        []string
	// per call
	cur, curStep int
	where        string
	whereReq     string
	err          error
}

type chainUse struct {
	name  string
	step  int
	where string
}

// text fills in s. literal escapes text that is written out (values and the
// text around references); ref writes a reference to a chained variable.
func (rs *resolver) text(s string, literal func(string) string, ref func(ident string) string, depth int) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "{{")
		if i < 0 {
			b.WriteString(literal(s))
			return b.String()
		}
		j := strings.Index(s[i+2:], "}}")
		if j < 0 {
			b.WriteString(literal(s))
			return b.String()
		}
		b.WriteString(literal(s[:i]))
		expr := strings.TrimSpace(s[i+2 : i+2+j])
		s = s[i+2+j+2:]
		b.WriteString(rs.expr(expr, literal, ref, depth))
	}
}

func (rs *resolver) expr(expr string, literal func(string) string, ref func(string) string, depth int) string {
	if strings.HasPrefix(expr, "$") {
		if rs.vs.dynamic != nil {
			if out, ok := rs.vs.dynamic(expr); ok {
				return out
			}
		}
		if why := dynamicReason(expr); why != "" && rs.err == nil {
			rs.err = fmt.Errorf("{{%s}}: %s", expr, why)
		}
		if rs.err == nil {
			rs.err = fmt.Errorf("{{%s}} has no brench equivalent: replace it with a value, a template such as {{uuid}} or {{randInt 1 100}}, or a --data column", expr)
		}
		return ""
	}
	if p, ok := rs.producer[expr]; ok && p < rs.cur {
		rs.uses = append(rs.uses, chainUse{expr, rs.curStep, rs.where})
		return ref(rs.ident[expr])
	}
	if rs.vs.private[expr] {
		n := envName(expr)
		rs.placeholders[n] = true
		return "${env:" + n + "}"
	}
	if v, ok := rs.vs.values[expr]; ok {
		if depth > 8 {
			if rs.err == nil {
				rs.err = fmt.Errorf("{{%s}} refers to itself through other variables", expr)
			}
			return ""
		}
		return rs.text(v, literal, ref, depth+1)
	}
	if _, ok := rs.producer[expr]; ok {
		// Set by this request or a later one: nothing has set it yet.
		if rs.err == nil {
			rs.err = fmt.Errorf("{{%s}} is set by a later request's response (or this one's), so it has no value yet; move the request that sets it first", expr)
		}
		return ""
	}
	n := envName(expr)
	rs.missing[expr] = true
	rs.placeholders[n] = true
	return "${env:" + n + "}"
}

var hostVarRe = regexp.MustCompile(`\{\{([^}]*)\}\}`)

func refVars(id string) string  { return "{{.Vars." + id + "}}" }
func refQuery(id string) string { return "{{queryescape .Vars." + id + "}}" }

// step resolves one request into a scenario step.
func (rs *resolver) step(r apiRequest, idx, stepIdx int) (models.Step, error) {
	rs.cur, rs.curStep, rs.err, rs.whereReq = idx, stepIdx, nil, r.Where
	var st models.Step
	st.Method = strings.ToUpper(strings.TrimSpace(r.Method))
	if st.Method == "" {
		st.Method = "GET"
	}
	switch st.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
	default:
		return st, fmt.Errorf("method %s is not supported", st.Method)
	}

	// Headers first: a Host header names the target of a URL that is only a path.
	headers := map[string]string{}
	canon := map[string]string{}
	hostHeader := ""
	for _, h := range r.Headers {
		rs.where = "header " + h.Name
		v := rs.text(h.Value, tmplLit, refVars, 0)
		k := strings.ToLower(h.Name)
		switch k {
		case "host":
			hostHeader = v
			continue
		case "content-length", "connection", "transfer-encoding":
			continue
		}
		if prev, ok := canon[k]; ok {
			sep := ", "
			if k == "cookie" {
				sep = "; "
			}
			headers[prev] += sep + v
			continue
		}
		if k == "authorization" && r.PlainBasic {
			v = rs.plainBasic(v)
		}
		canon[k] = h.Name
		headers[h.Name] = v
	}

	rs.where = "URL"
	raw := strings.TrimSpace(r.URL)
	u := rs.text(raw, tmplLit, refVars, 0)
	// The variables written where the scheme and host are.
	hostPart := raw
	if i := strings.Index(hostPart, "://"); i >= 0 {
		if j := strings.IndexAny(hostPart[i+3:], "/?#"); j >= 0 {
			hostPart = hostPart[:i+3+j]
		}
	} else if j := strings.IndexAny(hostPart, "/?#"); j >= 0 {
		hostPart = hostPart[:j]
	}
	var hostVars []string
	for _, m := range hostVarRe.FindAllStringSubmatch(hostPart, -1) {
		hostVars = append(hostVars, strings.TrimSpace(m[1]))
	}
	if strings.HasPrefix(u, "/") && hostHeader != "" {
		scheme := "http://"
		if strings.HasSuffix(hostHeader, ":443") {
			scheme = "https://"
		}
		u = scheme + hostHeader + u
	} else if !strings.Contains(u, "://") && u != "" && !strings.HasPrefix(u, "/") {
		u = "http://" + u // as REST Client, the JetBrains client and curl do
	}
	if err := literalHost(u); err != nil {
		var refs []string
		for _, n := range hostVars {
			refs = append(refs, "{{"+n+"}}")
		}
		msg := "the scheme and host must be written out (brench checks the target before a run)"
		if len(refs) > 0 {
			msg += ", but here they come from " + strings.Join(refs, ", ")
			if rs.vs.envHint != "" {
				msg += ", which " + plural3(len(refs), "has", "have") + " no value: pick an environment with --env (" + rs.vs.envHint + ")"
			} else {
				msg += ", which " + plural3(len(refs), "has", "have") + " no value in the file"
			}
		}
		if rs.err == nil {
			rs.err = fmt.Errorf("%s", msg)
		}
	}
	st.URL = encodeURLText(u)

	rs.where = "body"
	switch {
	case r.BodyParts != nil:
		var b strings.Builder
		for _, p := range r.BodyParts {
			if p.Literal {
				b.WriteString(tmplLit(p.Text))
			} else {
				b.WriteString(rs.text(p.Text, tmplLit, refVars, 0))
			}
		}
		st.Body = b.String()
	case r.BodyKind == "form":
		st.Body = rs.formBody(r.Body, r.Form)
	case r.BodyKind == "literal":
		st.Body = tmplLit(r.Body)
	default:
		st.Body = rs.text(r.Body, tmplLit, refVars, 0)
	}
	if len(headers) > 0 {
		st.Headers = headers
	}
	st.Name = r.Name
	if st.Name == "" {
		st.Name = st.Method + " " + pathOf(stripTmpl(st.URL))
	}
	if rs.err != nil {
		return st, rs.err
	}
	return st, nil
}

// plainBasic base64-encodes "Basic user:password" or "Basic user
// password" (the .http clients do it before sending). When a part is a
// placeholder or a chained value it cannot be encoded now: the header
// becomes Basic ${env:BASIC_AUTH}, with a note.
func (rs *resolver) plainBasic(v string) string {
	cred := strings.TrimSpace(v[len("Basic "):])
	if strings.Contains(cred, "{{") || hasPlaceholder(cred) {
		rs.placeholders["BASIC_AUTH"] = true
		rs.notes = append(rs.notes, rs.whereReq+": basic auth from variables cannot be encoded when importing: set BASIC_AUTH to base64 of user:password")
		return "Basic ${env:BASIC_AUTH}"
	}
	cred = strings.ReplaceAll(cred, "$${env:", "${env:") // tmplLit escapes
	user, pass, ok := strings.Cut(cred, ":")
	if !ok {
		user, pass, _ = strings.Cut(cred, " ")
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(user)+":"+strings.TrimSpace(pass)))
}

// stripTmpl turns {{.Vars.id}} into {id} so a step name reads like a route.
var tmplRefRe = regexp.MustCompile(`\{\{[^}]*?\.Vars\.([A-Za-z0-9_]+)[^}]*\}\}`)

func stripTmpl(s string) string { return tmplRefRe.ReplaceAllString(s, "{$1}") }

// formBody fills in an x-www-form-urlencoded body: literal values are
// query-escaped, chained values escaped when sent.
func (rs *resolver) formBody(body string, fields [][2]string) string {
	if fields == nil {
		if body == "" {
			return ""
		}
		for _, p := range strings.Split(body, "&") {
			k, v, _ := strings.Cut(p, "=")
			fields = append(fields, [2]string{k, v})
		}
	}
	esc := func(s string) string { return tmplLit(url.QueryEscape(s)) }
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = rs.text(f[0], esc, refQuery, 0) + "=" + rs.text(f[1], esc, refQuery, 0)
	}
	return strings.Join(parts, "&")
}

// encodeURLText percent-encodes what may not appear in a URL as written
// after its host (a space, quotes, <, >, `, {, }, |, \, ^ and non-ASCII
// bytes), as Postman, Bruno and REST Client do when they send it: a
// collection holds ?q=ada lovelace, which Go would send as a broken request
// line. Templates ({{...}}) and ${env:...} placeholders are left as they
// are, and so is an existing %XX.
func encodeURLText(u string) string {
	start := 0
	if i := strings.Index(u, "://"); i >= 0 {
		start = i + 3
	}
	j := strings.IndexAny(u[start:], "/?#")
	if j < 0 {
		return u
	}
	start += j
	var b strings.Builder
	b.WriteString(u[:start])
	rest := u[start:]
	for len(rest) > 0 {
		if strings.HasPrefix(rest, "{{") {
			if end := strings.Index(rest, "}}"); end >= 0 {
				b.WriteString(rest[:end+2])
				rest = rest[end+2:]
				continue
			}
		}
		if strings.HasPrefix(rest, "${env:") {
			if end := strings.IndexByte(rest, '}'); end >= 0 {
				b.WriteString(rest[:end+1])
				rest = rest[end+1:]
				continue
			}
		}
		c := rest[0]
		if c <= ' ' || c >= 0x7f || strings.IndexByte("\"<>`{}|\\^", c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
		rest = rest[1:]
	}
	return b.String()
}

// literalHost refuses a URL whose scheme, host or port is not written out.
func literalHost(u string) error {
	scheme, rest, ok := strings.Cut(u, "://")
	if !ok || scheme == "" {
		return fmt.Errorf("not an http(s) URL")
	}
	host := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		host = rest[:i]
	}
	if strings.Contains(scheme+host, "{{") || strings.Contains(scheme+host, "${") || host == "" {
		return fmt.Errorf("template host")
	}
	switch strings.ToLower(scheme) {
	case "http", "https":
	default:
		return fmt.Errorf("not an http(s) URL")
	}
	return nil
}

// SecretsPlaced is Secrets for configs whose ${env:NAME} placeholders are
// already final (the http, postman and bruno imports write them for
// private and missing variables and escape literal text themselves): it
// replaces the remaining secret-looking values and leaves placeholders
// alone.
func SecretsPlaced(cfg *models.TestConfig, redact bool) {
	if !redact {
		return
	}
	r := &redactor{byValue: map[string]string{}, used: map[string]bool{}}
	for _, n := range PlaceholderNames(cfg) {
		r.used[n] = true
		r.byValue["${env:"+n+"}"] = n
	}
	do := func(u, body *string, h map[string]string) {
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
}

// PlaceholderNames lists the ${env:NAME} variables cfg needs, sorted.
func PlaceholderNames(cfg *models.TestConfig) []string {
	seen := map[string]bool{}
	add := func(ss ...string) {
		for _, s := range ss {
			for _, m := range placeholderRe.FindAllStringSubmatch(s, -1) {
				seen[m[2]] = true
			}
		}
	}
	addAll := func(u, body string, h map[string]string) {
		add(u, body)
		for _, v := range h {
			add(v)
		}
	}
	addAll(cfg.URL, cfg.Body, cfg.Headers)
	if cfg.Scenario != nil {
		for _, st := range cfg.Scenario.Steps {
			addAll(st.URL, st.Body, st.Headers)
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// jsonPathSpec turns a script's JSON access (data.items[0].id,
// $.data["token"]) into brench's extract syntax (data.items.0.id), or "".
func jsonPathSpec(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "$")
	p = strings.TrimPrefix(p, ".")
	var parts []string
	for p != "" {
		switch p[0] {
		case '.':
			p = p[1:]
		case '[':
			end := strings.IndexByte(p, ']')
			if end < 0 {
				return ""
			}
			in := strings.Trim(p[1:end], `"' `)
			if in == "" || in == "*" {
				return ""
			}
			parts = append(parts, in)
			p = p[end+1:]
		default:
			end := strings.IndexAny(p, ".[")
			if end < 0 {
				end = len(p)
			}
			seg := p[:end]
			for _, c := range seg {
				word := c == '_' || c == '-' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
				if !word {
					return ""
				}
			}
			parts = append(parts, seg)
			p = p[end:]
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ".")
}

// commonDynamic translates the built-in variables the formats share.
func commonDynamic(expr string) (string, bool) {
	name, args, _ := strings.Cut(expr, " ")
	args = strings.TrimSpace(args)
	switch name {
	case "$guid", "$uuid", "$randomUUID", "$random.uuid":
		return "{{uuid}}", true
	case "$randomInt":
		if args == "" {
			return "{{randInt 0 1001}}", true // Postman: 0 to 1000
		}
		f := strings.Fields(args)
		if len(f) == 2 {
			lo, e1 := strconv.Atoi(f[0])
			hi, e2 := strconv.Atoi(f[1])
			if e1 == nil && e2 == nil {
				return fmt.Sprintf("{{randInt %d %d}}", lo, hi), true
			}
		}
	case "$timestamp", "$isoTimestamp", "$datetime", "$localDatetime":
		if out, _, ok := timeDynamic(name, args); ok {
			return out, true
		}
		return "", false
	case "$processEnv", "$env":
		if args != "" && !strings.HasPrefix(args, "%") {
			return "${env:" + args + "}", true
		}
	}
	if n, ok := strings.CutPrefix(name, "$env."); ok && args == "" && n != "" {
		return "${env:" + n + "}", true
	}
	if m := randIntCallRe.FindStringSubmatch(expr); m != nil {
		lo, _ := strconv.Atoi(m[1])
		hi, _ := strconv.Atoi(m[2])
		return fmt.Sprintf("{{randInt %d %d}}", lo, hi), true
	}
	if m := randStrCallRe.FindStringSubmatch(expr); m != nil {
		return "{{randString " + m[1] + "}}", true
	}
	return jetbrainsDynamic(expr)
}

var (
	randIntCallRe = regexp.MustCompile(`^\$random\.integer\(\s*(-?\d+)\s*,\s*(-?\d+)\s*\)$`)
	randStrCallRe = regexp.MustCompile(`^\$random\.alphanumeric\(\s*(\d+)\s*\)$`)
)

// scriptLine is a line of a script that the import translates: a variable
// set from the response, or a status assertion.
var (
	// client.global.set("token", response.body.token) (JetBrains),
	// pm.environment.set("token", pm.response.json().token) (Postman),
	// bru.setVar("token", res.body.token) (Bruno).
	setFromBodyRe = regexp.MustCompile(`(?:client\.global|pm\.(?:environment|collectionVariables|globals|variables)|bru)\.(?:set|setVar|setEnvVar)\(\s*["'\x60]([^"'\x60]+)["'\x60]\s*,\s*([A-Za-z_$][\w$]*(?:\(\))?)((?:\.[\w$-]+(?:\(\))?|\[[^\]]+\])*)\s*\)`)
	setFromHdrRe  = regexp.MustCompile(`(?:client\.global|pm\.(?:environment|collectionVariables|globals|variables)|bru)\.(?:set|setVar|setEnvVar)\(\s*["'\x60]([^"'\x60]+)["'\x60]\s*,\s*(?:response\.headers\.valueOf|pm\.response\.headers\.get|res\.getHeader|res\.headers\.get)\(\s*["'\x60]([^"'\x60]+)["'\x60]\s*\)\s*\)`)
	jsonAliasRe   = regexp.MustCompile(`(?:var|let|const)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:pm\.response\.json\(\)|JSON\.parse\(\s*(?:responseBody|pm\.response\.text\(\))\s*\)|response\.body|res\.body|res\.getBody\(\))`)
	statusRe      = regexp.MustCompile(`(?:pm\.response\.to\.have\.status\(\s*(\d{3})\s*\)|pm\.expect\(\s*pm\.response\.code\s*\)\.to\.(?:eql|equal|be\.equal|eq)\(\s*(\d{3})\s*\)|response\.status\s*===?\s*(\d{3})|res\.(?:status|getStatus\(\))\s*\)?\.to\.(?:equal|eql|eq)\(\s*(\d{3})\s*\)|expect\(\s*res\.(?:status|getStatus\(\))\s*\)\.to\.(?:equal|eql|eq)\(\s*(\d{3})\s*\))`)
	// lines that only wrap the statements above
	scriptNoiseRe = regexp.MustCompile(`^(?:[})\];,\s]*|//.*|/\*.*\*/|(?:pm|client)\.test\(.*(?:function\s*\(\s*\)|\(\s*\)\s*=>)\s*\{|test\(.*(?:function\s*\(\s*\)|\(\s*\)\s*=>)\s*\{|"use strict";?)$`)
)

// testOpenRe opens a named test block: pm.test("name", function () {,
// client.test("name", () => {, test("name", ...) (Bruno).
var testOpenRe = regexp.MustCompile(`^(?:(?:pm|client)\.)?test\(\s*(["'\x60])(.*?)["'\x60]\s*,\s*(?:async\s+)?(?:function\s*\(\s*\)|\(\s*\)\s*=>)\s*\{(.*)$`)

// readScript translates the statements of a response script brench can do
// itself (set a variable from the response body or a header; assert the
// status, a header, the body, a JSON value or the response time) into
// r.Sets, r.Status and r.Checks, and returns the statements it could not.
// bodyRoots are the names that mean the parsed response body
// (response.body, pm.response.json(), res.body). A check inside a named
// test block (pm.test("has an id", ...)) is named after it.
func readScript(lines []string, r *apiRequest, bodyRoots ...string) (rest []string) {
	roots := map[string]bool{}
	for _, b := range bodyRoots {
		roots[b] = true
	}
	test := ""
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		closes := false
		if m := testOpenRe.FindStringSubmatch(t); m != nil {
			test, t = m[2], strings.TrimSpace(m[3])
			if s, ok := strings.CutSuffix(strings.TrimSuffix(t, ";"), "})"); ok {
				t, closes = strings.TrimSpace(s), true
			}
		}
		for _, st := range splitStatements(t) {
			if !readStatement(st, r, roots, test) && !scriptNoiseRe.MatchString(st) {
				rest = append(rest, st)
			}
		}
		if closes || strings.HasPrefix(t, "})") {
			test = ""
		}
	}
	return rest
}

// splitStatements splits a line at top-level semicolons.
func splitStatements(t string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(t); i++ {
		c := t[i]
		if quote != 0 {
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ';':
			if depth == 0 {
				if s := strings.TrimSpace(t[start : i+1]); s != "" && s != ";" {
					out = append(out, s)
				}
				start = i + 1
			}
		}
	}
	if s := strings.TrimSpace(t[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

// readStatement translates one statement; false when it cannot.
func readStatement(t string, r *apiRequest, roots map[string]bool, test string) bool {
	did := false
	if m := jsonAliasRe.FindStringSubmatch(t); m != nil {
		roots[m[1]] = true
		did = true
	}
	for _, m := range setFromHdrRe.FindAllStringSubmatch(t, -1) {
		if r.Sets == nil {
			r.Sets = map[string]string{}
		}
		r.Sets[m[1]] = "header:" + m[2]
		did = true
	}
	for _, m := range setFromBodyRe.FindAllStringSubmatch(t, -1) {
		root, path := m[2], m[3]
		full := root + path
		spec := ""
		for b := range roots {
			if p, ok := strings.CutPrefix(full, b); ok {
				if p == "" {
					break
				}
				spec = jsonPathSpec(p)
				break
			}
		}
		if spec == "" {
			continue
		}
		if r.Sets == nil {
			r.Sets = map[string]string{}
		}
		r.Sets[m[1]] = spec
		did = true
	}
	if m := statusRe.FindStringSubmatch(t); m != nil {
		for _, g := range m[1:] {
			if g != "" {
				r.Status = g
			}
		}
		did = true
	}
	if !did {
		if c, ok := scriptCheck(t, roots); ok {
			if test != "" {
				c.Name = test
				n := 1
				for _, x := range r.Checks {
					if x.Name == c.Name || strings.HasPrefix(x.Name, test+" (") {
						n++
					}
				}
				if n > 1 {
					c.Name = fmt.Sprintf("%s (%d)", test, n)
				}
			}
			r.Checks = append(r.Checks, c)
			did = true
		}
	}
	return did
}

// firstLines shows up to n lines of a script in a message.
func firstLines(lines []string, n int) string {
	if len(lines) <= n {
		return strings.Join(lines, " | ")
	}
	return strings.Join(lines[:n], " | ") + fmt.Sprintf(" | ... (%d more)", len(lines)-n)
}

// envOnlyRe matches a value that is only a reference to an environment
// variable: {{$env.X}}, {{$processEnv X}}.
var envOnlyRe = regexp.MustCompile(`^\s*\{\{\s*\$(?:env\.[A-Za-z_][A-Za-z0-9_]*|processEnv\s+[A-Za-z_][A-Za-z0-9_]*)\s*\}\}\s*$`)

// envOnly reports whether v is only an environment variable reference: a
// secret-looking name holding one is not a secret written in the file, so
// it keeps that variable's name (key: {{process.env.API_KEY}} is
// ${env:API_KEY}, not a second ${env:KEY}).
func envOnly(v string) bool { return envOnlyRe.MatchString(v) }
