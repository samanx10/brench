package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/textenc"
)

// HTTPFileOptions controls `brench import http`.
type HTTPFileOptions struct {
	APIOptions
	// Path is the .http file, for messages and for files it names
	// (< ./body.json, environment files next to it).
	Path string
	// Env names the environment to use (http-client.env.json and
	// rest-client.environmentVariables in .vscode/settings.json).
	Env string
	// EnvFile and PrivateEnvFile name environment files; empty looks for
	// http-client.env.json and http-client.private.env.json next to Path.
	EnvFile, PrivateEnvFile string
	// ReadFile reads files the .http file names (nil = os.ReadFile).
	ReadFile func(string) ([]byte, error)
}

// httpFileMethods are the request-line methods of the .http format.
var httpFileMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true,
	"TRACE": true, "CONNECT": true, "GRAPHQL": true, "WEBSOCKET": true, "GRPC": true,
}

var (
	fileVarRe = regexp.MustCompile(`^@([A-Za-z_][\w.-]*)\s*=\s*(.*)$`)
	metaRe    = regexp.MustCompile(`^(?:#|//)\s*@([\w-]+)\s*(?:=\s*)?(.*)$`)
	// {{login.response.body.$.token}}, {{login.response.headers.X-Token}}
	reqVarRe = regexp.MustCompile(`\{\{\s*([A-Za-z_][\w-]*)\.(response|request)\.(body|headers)\.([^}]*?)\s*\}\}`)
)

// ImportHTTPFile reads a VS Code REST Client or JetBrains HTTP Client file
// (.http, .rest): requests separated by ###, file variables (@name = value),
// environments, and the simple parts of response handlers.
func ImportHTTPFile(data []byte, o HTTPFileOptions) (APIResult, error) {
	if o.ReadFile == nil {
		o.ReadFile = os.ReadFile
	}
	var res APIResult
	text := strings.ReplaceAll(string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))), "\r\n", "\n")
	reqs, fileVars, unsupported, notes := parseHTTPFile(text, o)
	res.Unsupported = append(res.Unsupported, unsupported...)
	res.Notes = append(res.Notes, notes...)
	if len(reqs) == 0 {
		return res, fmt.Errorf("no requests found: a .http file holds lines such as GET https://api.example.com/items, separated by ###")
	}

	vs := &varSet{values: map[string]string{}, private: map[string]bool{}, dynamic: commonDynamic}
	envNotes, err := loadHTTPEnvs(o, vs)
	if err != nil {
		return res, err
	}
	res.Notes = append(res.Notes, envNotes...)
	// File variables override the environment, as in both clients.
	for k, v := range fileVars {
		vs.values[k] = v
		delete(vs.private, k)
	}
	if !o.ShowSecrets {
		for k := range vs.values {
			if sensitiveParam(k) && !vs.private[k] && !envOnly(vs.values[k]) {
				vs.private[k] = true // a secret-looking value is a placeholder too
			}
		}
	}
	out, err := apiBuild(reqs, vs, o.APIOptions)
	out.Unsupported = append(res.Unsupported, out.Unsupported...)
	out.Notes = append(res.Notes, out.Notes...)
	return out, err
}

// parseHTTPFile splits the file into requests.
func parseHTTPFile(text string, o HTTPFileOptions) (reqs []apiRequest, fileVars map[string]string, unsupported, notes []string) {
	fileVars = map[string]string{}
	lines := strings.Split(text, "\n")
	type block struct {
		title string
		lines []string
		start int
	}
	var blocks []block
	cur := block{start: 1}
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "###") {
			blocks = append(blocks, cur)
			cur = block{title: strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#")), start: i + 2}
			continue
		}
		cur.lines = append(cur.lines, l)
	}
	blocks = append(blocks, cur)

	names := map[string]int{} // @name -> index in reqs
	ignoredMeta := map[string]bool{}
	for _, b := range blocks {
		r := apiRequest{Name: b.title}
		state := 0 // 0 before the request line, 1 URL continuation and headers, 2 body
		var body []string
		var handler []string
		inHandler, inPre := false, false
		external := ""
		for k, l := range b.lines {
			t := strings.TrimSpace(l)
			lineNo := b.start + k
			if inHandler || inPre {
				end := strings.Contains(t, "%}")
				if before, _, ok := strings.Cut(t, "%}"); ok {
					t = before
				}
				if inHandler {
					handler = append(handler, t)
				}
				if end {
					inHandler, inPre = false, false
				}
				continue
			}
			switch state {
			case 0:
				switch {
				case t == "":
					continue
				case strings.HasPrefix(t, "< {%"):
					unsupported = append(unsupported, fmt.Sprintf("line %d: a pre-request script (< {%% ... %%}) is JavaScript and was not imported", lineNo))
					inPre = !strings.Contains(t[4:], "%}")
					continue
				}
				if m := metaRe.FindStringSubmatch(t); m != nil {
					switch strings.ToLower(m[1]) {
					case "name":
						r.Name = strings.TrimSpace(m[2])
					default:
						ignoredMeta["@"+m[1]] = true
					}
					continue
				}
				if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") {
					continue
				}
				if m := fileVarRe.FindStringSubmatch(t); m != nil {
					fileVars[m[1]] = strings.TrimSpace(m[2])
					continue
				}
				// The request line: [METHOD] URL [HTTP/x].
				f := strings.Fields(t)
				if len(f) > 0 && httpFileMethods[strings.ToUpper(f[0])] && len(f) > 1 {
					r.Method = strings.ToUpper(f[0])
					f = f[1:]
				}
				if n := len(f); n > 1 && strings.HasPrefix(strings.ToUpper(f[n-1]), "HTTP/") {
					f = f[:n-1]
				}
				r.URL = strings.Join(f, " ") // a space in it is sent encoded (%20), as the clients do
				r.Where = fmt.Sprintf("request %d", len(reqs)+1)
				if r.Name != "" {
					r.Where += " (" + r.Name + ")"
				}
				state = 1
			case 1:
				if t == "" {
					state = 2
					continue
				}
				if len(r.Headers) == 0 && (l[0] == ' ' || l[0] == '\t') {
					if f := strings.Fields(t); len(f) > 1 && strings.HasPrefix(strings.ToUpper(f[len(f)-1]), "HTTP/") {
						t = strings.Join(f[:len(f)-1], " ")
					}
					r.URL += t // a query on the next lines (?a=1 / &b=2), each line trimmed
					continue
				}
				if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") {
					continue
				}
				name, val, ok := strings.Cut(t, ":")
				if !ok || strings.TrimSpace(name) == "" || strings.ContainsAny(strings.TrimSpace(name), " \t") {
					// No blank line before the body: treat the rest as body.
					state = 2
					body = append(body, l)
					continue
				}
				h := Header{strings.TrimSpace(name), strings.TrimSpace(val)}
				if strings.EqualFold(h.Name, "authorization") && len(h.Value) > 6 && strings.EqualFold(h.Value[:6], "basic ") {
					// user:password or user password, not yet base64 (which
					// never holds a colon or a space): the clients encode it.
					h.Value = "Basic " + strings.TrimSpace(h.Value[6:])
					r.PlainBasic = strings.ContainsAny(h.Value[6:], ": ")
				}
				r.Headers = append(r.Headers, h)
			case 2:
				switch {
				case strings.HasPrefix(t, "> {%"):
					inner := strings.TrimSpace(t[4:])
					if before, _, ok := strings.Cut(inner, "%}"); ok {
						handler = append(handler, before)
					} else {
						handler = append(handler, inner)
						inHandler = true
					}
					continue
				case strings.HasPrefix(t, ">>"), strings.HasPrefix(t, "<>"):
					continue // response saved to or compared with a file: nothing to send
				case strings.HasPrefix(t, "> "):
					external = strings.TrimSpace(t[2:])
					continue
				}
				body = append(body, l)
			}
		}
		if r.URL == "" {
			continue // a block with only variables or comments
		}
		if r.Method == "" {
			r.Method = "GET"
		}
		// Body: trailing blank lines are not part of it, nor comment lines
		// after a blank line (a comment about the next request, before its ###).
		trimBlank := func() {
			for len(body) > 0 && strings.TrimSpace(body[len(body)-1]) == "" {
				body = body[:len(body)-1]
			}
		}
		trimBlank()
		isComment := func(l string) bool {
			t := strings.TrimSpace(l)
			return strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//")
		}
		j := len(body)
		for j > 0 && isComment(body[j-1]) {
			j--
		}
		if j < len(body) && (j == 0 || strings.TrimSpace(body[j-1]) == "") {
			body = body[:j]
			trimBlank()
		}
		r.Body = strings.Join(body, "\n")
		switch p, single := strings.CutPrefix(strings.TrimSpace(r.Body), "<"); {
		case single && len(body) == 1 && !strings.HasPrefix(p, ">"):
			r.Body = readBodyFile(strings.TrimSpace(p), o, &r)
		case multipartType(r.Headers):
			r.Body, r.BodyParts = "", multipartParts(body, o, &r)
		case formType(r.Headers) && len(body) > 1:
			// A form body may go over several lines (name=a / &b=c):
			// REST Client trims and joins them.
			var b strings.Builder
			for _, bl := range body {
				b.WriteString(strings.TrimSpace(bl))
			}
			r.Body = b.String()
		case len(body) > 1 && strings.HasPrefix(strings.TrimSpace(body[0]), "< "):
			r.Skip = "the body mixes text and < file includes; write the body out, or send it as multipart/form-data with a Content-Type header"
		default:
			for _, bl := range body {
				if strings.HasPrefix(strings.TrimSpace(bl), "< ") {
					r.Skip = "the body includes a file (< file) but is not multipart/form-data; write it out or add the multipart Content-Type header"
					break
				}
			}
		}
		switch r.Method {
		case "GRAPHQL":
			r.Method = "POST"
			r.Body = graphQLBody(r.Body)
			setDefaultHeader(&r, "Content-Type", "application/json")
		case "WEBSOCKET", "GRPC", "TRACE", "CONNECT":
			r.Skip = fmt.Sprintf("%s requests are not HTTP load: use brench ws or brench grpc", r.Method)
		}
		for i, h := range r.Headers {
			if strings.EqualFold(h.Name, "X-Request-Type") && strings.EqualFold(h.Value, "GraphQL") {
				r.Headers = append(r.Headers[:i:i], r.Headers[i+1:]...)
				r.Body = graphQLBody(r.Body)
				break
			}
		}
		if len(handler) > 0 {
			rest := readScript(handler, &r, "response.body")
			if len(rest) > 0 {
				unsupported = append(unsupported, fmt.Sprintf("%s: the response handler is JavaScript; brench reads client.global.set(NAME, response.body.PATH) and client.assert on the status, a header, the body or a JSON value; not imported: %s", r.Where, firstLines(rest, 5)))
			}
		}
		if external != "" {
			unsupported = append(unsupported, fmt.Sprintf("%s: the response handler script %s was not imported (scripts do not run in brench; use extract: and check: in the config)", r.Where, external))
		}
		if r.Name != "" {
			if _, dup := names[r.Name]; !dup {
				names[r.Name] = len(reqs)
			}
		}
		reqs = append(reqs, r)
	}
	if len(ignoredMeta) > 0 {
		var m []string
		for k := range ignoredMeta {
			m = append(m, k)
		}
		sort.Strings(m)
		notes = append(notes, "ignored request settings "+strings.Join(m, ", ")+" (brench follows up to 3 redirects and keeps no cookies unless the config says cookies: true)")
	}
	// REST Client request variables: {{login.response.body.$.token}} becomes
	// an extract on the request named login and a chained value.
	for i := range reqs {
		r := &reqs[i]
		rewrite := func(s string) string {
			return reqVarRe.ReplaceAllStringFunc(s, func(m string) string {
				g := reqVarRe.FindStringSubmatch(m)
				name, part, where, path := g[1], g[2], g[3], strings.TrimSpace(g[4])
				j, ok := names[name]
				if !ok || j >= i {
					if r.Skip == "" {
						r.Skip = fmt.Sprintf("{{%s.%s.%s.%s}} names a request %q that does not come before this one", name, part, where, path, name)
					}
					return m
				}
				spec := ""
				switch {
				case part != "response":
					spec = ""
				case where == "headers":
					spec = "header:" + path
				case path == "*" || path == "$":
					spec = ""
				case strings.HasPrefix(path, "$"):
					spec = jsonPathSpec(path)
				}
				if spec == "" {
					if r.Skip == "" {
						r.Skip = fmt.Sprintf("{{%s.%s.%s.%s}}: brench can chain a JSON path ($.a.b) or a response header from an earlier request, not this", name, part, where, path)
					}
					return m
				}
				v := varName(name + "_" + lastSeg(spec))
				if reqs[j].Sets == nil {
					reqs[j].Sets = map[string]string{}
				}
				reqs[j].Sets[v] = spec
				return "{{" + v + "}}"
			})
		}
		r.URL = rewrite(r.URL)
		r.Body = rewrite(r.Body)
		for k := range r.Headers {
			r.Headers[k].Value = rewrite(r.Headers[k].Value)
		}
	}
	return reqs, fileVars, unsupported, notes
}

func lastSeg(spec string) string {
	spec = strings.TrimPrefix(spec, "header:")
	if i := strings.LastIndexByte(spec, '.'); i >= 0 {
		return spec[i+1:]
	}
	return spec
}

// varName is a variable name made of letters, digits and _.
func varName(s string) string { return varFor(s, map[string]bool{}) }

func setDefaultHeader(r *apiRequest, name, value string) {
	for _, h := range r.Headers {
		if strings.EqualFold(h.Name, name) {
			return
		}
	}
	r.Headers = append(r.Headers, Header{name, value})
}

// graphQLBody turns a REST Client GraphQL body (the query, a blank line,
// then the variables as JSON) into the JSON a GraphQL server takes.
func graphQLBody(body string) string {
	q, vars, _ := strings.Cut(body, "\n\n")
	m := map[string]any{"query": strings.TrimSpace(q)}
	if v := strings.TrimSpace(vars); v != "" {
		var x any
		if json.Unmarshal([]byte(v), &x) == nil {
			m["variables"] = x
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// readBodyFile reads `< ./body.json` (or `<@ ./body.json`, whose variables are
// filled in), relative to the .http file. A file bigger than 1 MiB is refused.
func readBodyFile(spec string, o HTTPFileOptions, r *apiRequest) string {
	b, vars, skip := readIncluded(spec, o)
	if skip != "" {
		r.Skip = skip
		return ""
	}
	if !vars {
		r.BodyKind = "literal" // sent as it is: variables in it are not filled in
	}
	return b
}

// readIncluded reads the file a `< path` or `<@ path` line names; vars is
// true for <@ (its {{variables}} are filled in). skip says why it cannot be
// read.
func readIncluded(spec string, o HTTPFileOptions) (content string, vars bool, skip string) {
	vars = strings.HasPrefix(spec, "@")
	spec = strings.TrimSpace(strings.TrimPrefix(spec, "@"))
	if strings.Contains(spec, "{{") {
		return "", false, "the body file's path holds a variable; write the path out"
	}
	p := spec
	if !filepath.IsAbs(p) && o.Path != "" {
		p = filepath.Join(filepath.Dir(o.Path), p)
	}
	b, err := o.ReadFile(p)
	if err != nil {
		return "", false, fmt.Sprintf("the body file %s: %v", spec, err)
	}
	if len(b) > 1<<20 {
		return "", false, fmt.Sprintf("the body file %s is over 1 MiB", spec)
	}
	return string(b), vars, ""
}

// multipartType reports whether the request's Content-Type is multipart.
func formType(hs []Header) bool {
	for _, h := range hs {
		if strings.EqualFold(h.Name, "content-type") {
			return strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.Value)), "application/x-www-form-urlencoded")
		}
	}
	return false
}

func multipartType(hs []Header) bool {
	for _, h := range hs {
		if strings.EqualFold(h.Name, "content-type") {
			return strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.Value)), "multipart/")
		}
	}
	return false
}

// multipartParts builds a multipart body as both clients send it: the lines
// joined with CRLF (the multipart line ending), and a `< file` line inside a
// part replaced by the file's content, sent as it is (`<@ file` fills in its
// variables).
func multipartParts(lines []string, o HTTPFileOptions, r *apiRequest) []bodyPart {
	var parts []bodyPart
	add := func(text string, literal bool) {
		if n := len(parts); n > 0 && parts[n-1].Literal == literal {
			parts[n-1].Text += text
			return
		}
		parts = append(parts, bodyPart{Text: text, Literal: literal})
	}
	for i, l := range lines {
		if i > 0 {
			add("\r\n", true)
		}
		t := strings.TrimSpace(l)
		if p, ok := strings.CutPrefix(t, "<"); ok && !strings.HasPrefix(p, ">") && (strings.HasPrefix(p, " ") || strings.HasPrefix(p, "@")) {
			content, vars, skip := readIncluded(strings.TrimSpace(p), o)
			if skip != "" {
				r.Skip = skip
				return nil
			}
			add(content, !vars)
			continue
		}
		add(l, false)
	}
	add("\r\n", true)
	return parts
}

// loadHTTPEnvs loads the environment named by o.Env from
// http-client.env.json (+ .private), or REST Client's settings.
func loadHTTPEnvs(o HTTPFileOptions, vs *varSet) (notes []string, err error) {
	dir := "."
	if o.Path != "" {
		dir = filepath.Dir(o.Path)
	}
	pub, priv := o.EnvFile, o.PrivateEnvFile
	explicit := pub != "" || priv != ""
	if pub == "" && !explicit {
		pub = filepath.Join(dir, "http-client.env.json")
	}
	if priv == "" && !explicit {
		priv = filepath.Join(dir, "http-client.private.env.json")
	}
	envs := map[string]bool{}
	type src struct {
		path    string
		private bool
		vals    map[string]map[string]string
	}
	var srcs []src
	for _, f := range []struct {
		p       string
		private bool
	}{{pub, false}, {priv, true}} {
		if f.p == "" {
			continue
		}
		b, rerr := o.ReadFile(f.p)
		if rerr != nil {
			if explicit {
				return nil, fmt.Errorf("environment file: %v", rerr)
			}
			continue
		}
		m, perr := parseEnvJSON(textenc.Decode(b))
		if perr != nil {
			return nil, fmt.Errorf("%s: %v", filepath.Base(f.p), perr)
		}
		srcs = append(srcs, src{f.p, f.private, m})
		for k := range m {
			if k != "$shared" {
				envs[k] = true
			}
		}
	}
	// REST Client keeps its environments in .vscode/settings.json.
	if !explicit {
		if m, p := restClientSettings(dir, o.ReadFile); m != nil {
			srcs = append(srcs, src{p, false, m})
			for k := range m {
				if k != "$shared" {
					envs[k] = true
				}
			}
		}
	}
	var list []string
	for k := range envs {
		list = append(list, k)
	}
	sort.Strings(list)
	if len(list) > 0 {
		vs.envHint = "environments: " + strings.Join(list, ", ")
	}
	if o.Env == "" {
		// $shared still applies.
		for _, s := range srcs {
			for k, v := range s.vals["$shared"] {
				vs.values[k] = v
				vs.private[k] = s.private
			}
		}
		return nil, nil
	}
	if !envs[o.Env] {
		if len(list) == 0 {
			return nil, fmt.Errorf("--env %s: no environment file found (looked for http-client.env.json and http-client.private.env.json next to the file, and rest-client.environmentVariables in .vscode/settings.json); name one with --env-file", o.Env)
		}
		msg := fmt.Sprintf("--env %s: no such environment (%s)", o.Env, strings.Join(list, ", "))
		if s := flagx.Suggest(o.Env, list); len(s) > 0 {
			msg += fmt.Sprintf("; did you mean %s?", s[0])
		}
		return nil, fmt.Errorf("%s", msg)
	}
	private := false
	for _, s := range srcs {
		for _, env := range []string{"$shared", o.Env} {
			for k, v := range s.vals[env] {
				vs.values[k] = v
				vs.private[k] = s.private
				private = private || s.private
			}
		}
	}
	if private {
		notes = append(notes, "values from the private environment file are never written out: they became ${env:NAME} placeholders")
	}
	return notes, nil
}

// parseEnvJSON reads {"dev": {"host": "x", "port": 8080}, ...}. Values that
// are objects (SSL settings, auth configs) are left out.
func parseEnvJSON(b []byte) (map[string]map[string]string, error) {
	var raw map[string]map[string]any
	if err := json.Unmarshal(stripJSONC(b), &raw); err != nil {
		return nil, fmt.Errorf("not an environment file (want {\"dev\": {\"name\": \"value\"}}): %v", err)
	}
	out := map[string]map[string]string{}
	for env, vals := range raw {
		m := map[string]string{}
		for k, v := range vals {
			switch x := v.(type) {
			case string:
				m[k] = x
			case float64, bool:
				m[k] = fmt.Sprint(x)
			}
		}
		out[env] = m
	}
	return out, nil
}

// restClientSettings finds rest-client.environmentVariables in
// .vscode/settings.json in dir or a parent (up to 4 levels).
func restClientSettings(dir string, read func(string) ([]byte, error)) (map[string]map[string]string, string) {
	d := dir
	for range 5 {
		p := filepath.Join(d, ".vscode", "settings.json")
		if b, err := read(p); err == nil {
			var s map[string]json.RawMessage
			if json.Unmarshal(stripJSONC(b), &s) == nil {
				if ev, ok := s["rest-client.environmentVariables"]; ok {
					if m, err := parseEnvJSON(ev); err == nil {
						return m, p
					}
				}
			}
			return nil, ""
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return nil, ""
}

// stripJSONC removes // and /* */ comments and trailing commas (VS Code
// settings files have them), leaving strings alone.
func stripJSONC(b []byte) []byte {
	var out []byte
	inStr, esc := false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out = append(out, c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			out = append(out, c)
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			out = append(out, '\n')
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			i += 2
			for i+1 < len(b) && (b[i] != '*' || b[i+1] != '/') {
				i++
			}
			i++
		case c == ',':
			j := i + 1
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\n' || b[j] == '\r') {
				j++
			}
			if j < len(b) && (b[j] == '}' || b[j] == ']') {
				continue
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}
