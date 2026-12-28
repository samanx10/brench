package importer

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/textenc"
)

// PostmanOptions controls `brench import postman`.
type PostmanOptions struct {
	APIOptions
	// Environment is an exported Postman environment (JSON), or nil.
	Environment []byte
	// Folder imports only the requests under this folder (by name or
	// path, "Users/Admin").
	Folder string
	// Dir is the collection file's folder; form-data files are read
	// relative to it. ReadFile reads them (nil = os.ReadFile).
	Dir      string
	ReadFile func(string) ([]byte, error)
}

type pmCollection struct {
	Info struct {
		Name   string `json:"name"`
		Schema string `json:"schema"`
	} `json:"info"`
	Item     []pmItem `json:"item"`
	Variable []pmKV   `json:"variable"`
	Auth     *pmAuth  `json:"auth"`
	Event    []pmEvent
}

type pmItem struct {
	Name    string          `json:"name"`
	Item    []pmItem        `json:"item"`
	Request json.RawMessage `json:"request"`
	Event   []pmEvent       `json:"event"`
	Auth    *pmAuth         `json:"auth"` // folders
}

type pmKV struct {
	Key      string `json:"key"`
	Value    any    `json:"value"`
	Type     string `json:"type"`
	Disabled bool   `json:"disabled"`
	Enabled  *bool  `json:"enabled"` // environments
	Src      any    `json:"src"`     // formdata files
	// ContentType is a form-data part's type.
	ContentType string `json:"contentType"`
}

func (kv pmKV) on() bool { return !kv.Disabled && (kv.Enabled == nil || *kv.Enabled) }

func (kv pmKV) str() string {
	switch v := kv.Value.(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

type pmEvent struct {
	Listen string `json:"listen"`
	Script struct {
		Exec any `json:"exec"` // a list of lines or one string
	} `json:"script"`
}

func (e pmEvent) lines() []string {
	switch x := e.Script.Exec.(type) {
	case string:
		return strings.Split(x, "\n")
	case []any:
		var out []string
		for _, l := range x {
			if s, ok := l.(string); ok {
				out = append(out, strings.Split(s, "\n")...)
			}
		}
		return out
	}
	return nil
}

type pmAuth struct {
	Type   string   `json:"type"`
	Bearer pmKVList `json:"bearer"`
	Basic  pmKVList `json:"basic"`
	APIKey pmKVList `json:"apikey"`
	OAuth2 pmKVList `json:"oauth2"`
}

// pmKVList is an auth type's settings: a list of {key, value} (v2.1) or
// an object {"token": "..."} (v2.0 collections).
type pmKVList []pmKV

func (l *pmKVList) UnmarshalJSON(b []byte) error {
	var list []pmKV
	if err := json.Unmarshal(b, &list); err == nil {
		*l = list
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		return fmt.Errorf("want a list of {key, value} or an object")
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		*l = append(*l, pmKV{Key: k, Value: obj[k]})
	}
	return nil
}

func pmAuthValue(list []pmKV, key string) string {
	for _, kv := range list {
		if kv.Key == key {
			return kv.str()
		}
	}
	return ""
}

type pmRequest struct {
	Method string          `json:"method"`
	Header []pmKV          `json:"header"`
	URL    json.RawMessage `json:"url"`
	Body   *struct {
		Mode       string `json:"mode"`
		Raw        string `json:"raw"`
		URLEncoded []pmKV `json:"urlencoded"`
		FormData   []pmKV `json:"formdata"`
		GraphQL    *struct {
			Query     string `json:"query"`
			Variables string `json:"variables"`
		} `json:"graphql"`
		Disabled bool `json:"disabled"`
		Options  struct {
			Raw struct {
				Language string `json:"language"`
			} `json:"raw"`
		} `json:"options"`
	} `json:"body"`
	Auth *pmAuth `json:"auth"`
}

type pmURL struct {
	Raw      string `json:"raw"`
	Protocol string `json:"protocol"`
	Host     any    `json:"host"`
	Path     any    `json:"path"`
	Port     string `json:"port"`
	Query    []pmKV `json:"query"`
	Variable []pmKV `json:"variable"`
}

// ImportPostman reads a Postman collection (v2.1 or v2.0) and, optionally,
// an environment: folders in order become sequence steps named
// "Folder / Request", variables are filled in, auth becomes headers, and
// the simple parts of test scripts (pm.environment.set from the response,
// status assertions) become extract rules and checks.
func ImportPostman(data []byte, o PostmanOptions) (APIResult, error) {
	var res APIResult
	var c pmCollection
	data = textenc.Decode(data)
	if err := json.Unmarshal(data, &c); err != nil {
		return res, fmt.Errorf("not a Postman collection (want the JSON from Export > Collection v2.1): %v", err)
	}
	if c.Info.Schema != "" && !strings.Contains(c.Info.Schema, "v2.") {
		return res, fmt.Errorf("collection schema %s: brench reads Postman collections v2.0 and v2.1 (export again as v2.1)", c.Info.Schema)
	}
	if len(c.Item) == 0 {
		return res, fmt.Errorf("the collection has no requests (want the JSON from Export > Collection v2.1)")
	}
	vs := &varSet{values: map[string]string{}, private: map[string]bool{}, dynamic: postmanDynamic}
	for _, kv := range c.Variable {
		if kv.on() {
			vs.values[kv.Key] = kv.str()
			if kv.Type == "secret" {
				vs.private[kv.Key] = true
			}
		}
	}
	if o.Environment != nil {
		var env struct {
			Name   string `json:"name"`
			Values []pmKV `json:"values"`
		}
		if err := json.Unmarshal(textenc.Decode(o.Environment), &env); err != nil || env.Values == nil {
			return res, fmt.Errorf("--environment: not a Postman environment (want the JSON from Environments > Export)")
		}
		secrets := 0
		for _, kv := range env.Values {
			if !kv.on() {
				continue
			}
			vs.values[kv.Key] = kv.str()
			delete(vs.private, kv.Key)
			if kv.Type == "secret" {
				vs.private[kv.Key] = true
				secrets++
			}
		}
		if secrets > 0 {
			res.Notes = append(res.Notes, "secret environment values are never written out: they became ${env:NAME} placeholders")
		}
	}
	if !o.ShowSecrets {
		for k := range vs.values {
			if sensitiveParam(k) && !envOnly(vs.values[k]) {
				vs.private[k] = true
			}
		}
	}

	w := &pmWalker{res: &res, dir: o.Dir, readFile: o.ReadFile}
	w.scripts("collection", c.Event)
	var all []pmFound
	w.walk(c.Item, nil, c.Auth, &all)
	var picked []pmFound
	if o.Folder != "" {
		f := strings.Trim(o.Folder, "/")
		var folders []string
		seen := map[string]bool{}
		for _, x := range all {
			for i := range x.path {
				p := strings.Join(x.path[:i+1], "/")
				if !seen[p] {
					seen[p] = true
					folders = append(folders, p)
				}
			}
			p := strings.Join(x.path, "/")
			if strings.EqualFold(p, f) || strings.HasPrefix(strings.ToLower(p)+"/", strings.ToLower(f)+"/") || (len(x.path) > 0 && strings.EqualFold(x.path[len(x.path)-1], f)) {
				picked = append(picked, x)
			}
		}
		if len(picked) == 0 {
			msg := fmt.Sprintf("--folder %s: no such folder", o.Folder)
			if len(folders) > 0 {
				sort.Strings(folders)
				msg += " (" + strings.Join(folders, ", ") + ")"
				if s := flagx.Suggest(f, folders); len(s) > 0 {
					msg += "; did you mean " + s[0] + "?"
				}
			}
			return res, fmt.Errorf("%s", msg)
		}
		// Messages about requests and folders left out are not the user's concern.
		keep := map[string]bool{}
		for _, x := range picked {
			keep[x.req.Name+": "] = true
			for i := range x.path {
				keep["folder "+strings.Join(x.path[:i+1], "/")+": "] = true
			}
		}
		owned := func(msgs []string) []string {
			var out []string
			for _, m := range msgs {
				drop := false
				for _, x := range all {
					if strings.HasPrefix(m, x.req.Name+": ") && !keep[x.req.Name+": "] {
						drop = true
					}
				}
				if strings.HasPrefix(m, "folder ") {
					head, _, _ := strings.Cut(m, ": ")
					drop = !keep[head+": "]
				}
				if !drop {
					out = append(out, m)
				}
			}
			return out
		}
		res.Unsupported, res.Notes = owned(res.Unsupported), owned(res.Notes)
	} else {
		picked = all
	}
	reqs := make([]apiRequest, len(picked))
	for i, x := range picked {
		reqs[i] = x.req
		reqs[i].Where = fmt.Sprintf("request %d (%s)", i+1, x.req.Name)
	}
	out, err := apiBuild(reqs, vs, o.APIOptions)
	out.Notes = append(res.Notes, out.Notes...)
	out.Unsupported = append(res.Unsupported, out.Unsupported...)
	if err == nil {
		out.Config.Name = c.Info.Name
	}
	return out, err
}

type pmFound struct {
	req  apiRequest
	path []string // folder names
}

type pmWalker struct {
	res *APIResult
	// dir is the collection file's folder: form-data file parts (src) are
	// read relative to it.
	dir      string
	readFile func(string) ([]byte, error)
}

// fileContent reads a form-data file part's src (a path, or a list with
// one path), relative to the collection's folder. A file that cannot be
// read is sent empty, with a note: the collection holds only its path.
func (w *pmWalker) fileContent(p *formPart, src any, name string) {
	path := ""
	switch x := src.(type) {
	case string:
		path = x
	case []any:
		if len(x) > 0 {
			path, _ = x[0].(string)
		}
		if len(x) > 1 {
			w.res.Notes = append(w.res.Notes, fmt.Sprintf("%s: form-data part %s names %d files; brench sends the first", name, p.name, len(x)))
		}
	}
	p.filename = "file"
	if path == "" {
		w.res.Notes = append(w.res.Notes, fmt.Sprintf("%s: form-data part %s names no file, so it is sent empty", name, p.name))
		return
	}
	p.filename = filepath.Base(filepath.FromSlash(strings.ReplaceAll(path, `\`, "/")))
	if p.ctype == "" {
		p.ctype = guessType(p.filename)
	}
	full := path
	if !filepath.IsAbs(full) {
		full = filepath.Join(w.dir, full)
	}
	read := w.readFile
	if read == nil {
		read = os.ReadFile
	}
	b, err := read(full)
	switch {
	case err != nil:
		w.res.Notes = append(w.res.Notes, fmt.Sprintf("%s: form-data file %s was not found (looked for %s), so its part is sent empty; put the file there and import again", name, path, filepath.ToSlash(full)))
	case len(b) > 1<<20:
		w.res.Notes = append(w.res.Notes, fmt.Sprintf("%s: form-data file %s is over 1 MiB, so its part is sent empty", name, path))
	default:
		p.value = string(b)
	}
}

// scripts reports collection- and folder-level scripts: they run for
// every request in Postman and cannot run in brench.
func (w *pmWalker) scripts(where string, evs []pmEvent) {
	for _, e := range evs {
		lines := nonEmpty(e.lines())
		if len(lines) == 0 {
			continue
		}
		w.res.Unsupported = append(w.res.Unsupported, fmt.Sprintf("%s: the %s script (%d %s) was not imported; scripts do not run in brench: %s", where, scriptKind(e.Listen), len(lines), plural3(len(lines), "line", "lines"), firstLines(trimAll(lines), 3)))
	}
}

func scriptKind(listen string) string {
	if listen == "prerequest" {
		return "pre-request"
	}
	return listen
}

func trimAll(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimSpace(l)
	}
	return out
}

func nonEmpty(lines []string) []string {
	var out []string
	for _, l := range lines {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "//") {
			out = append(out, l)
		}
	}
	return out
}

func (w *pmWalker) walk(items []pmItem, path []string, auth *pmAuth, out *[]pmFound) {
	for _, it := range items {
		if it.Request == nil {
			// A folder.
			a := auth
			if it.Auth != nil && it.Auth.Type != "inherit" {
				a = it.Auth
			}
			p := append(append([]string(nil), path...), it.Name)
			w.scripts("folder "+strings.Join(p, "/"), it.Event)
			w.walk(it.Item, p, a, out)
			continue
		}
		name := it.Name
		if len(path) > 0 {
			name = strings.Join(path, " / ") + " / " + it.Name
		}
		r := w.request(it, name, auth)
		*out = append(*out, pmFound{r, path})
	}
}

func (w *pmWalker) request(it pmItem, name string, inherited *pmAuth) apiRequest {
	r := apiRequest{Name: name}
	var pr pmRequest
	if len(it.Request) > 0 && it.Request[0] == '"' {
		var u string
		_ = json.Unmarshal(it.Request, &u)
		pr.Method, pr.URL = "GET", json.RawMessage(it.Request)
	} else if err := json.Unmarshal(it.Request, &pr); err != nil {
		r.Skip = "the request is not in the collection format brench reads: " + err.Error()
		return r
	}
	r.Method = strings.ToUpper(pr.Method)
	if r.Method == "" {
		r.Method = "GET"
	}
	r.URL = pmRawURL(pr.URL)
	for _, h := range pr.Header {
		if h.on() && h.Key != "" {
			r.Headers = append(r.Headers, Header{h.Key, h.str()})
		}
	}
	if b := pr.Body; b != nil && !b.Disabled {
		switch b.Mode {
		case "raw", "":
			r.Body = b.Raw
			if b.Raw != "" && !pmHasHeader(r.Headers, "content-type") {
				// Postman sends the type of the body's language.
				ct := map[string]string{"json": "application/json", "xml": "application/xml", "html": "text/html", "text": "text/plain", "javascript": "application/javascript"}[strings.ToLower(b.Options.Raw.Language)]
				if t := strings.TrimSpace(b.Raw); ct == "" && (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) {
					ct = "application/json"
				}
				if ct != "" {
					r.Headers = append(r.Headers, Header{"Content-Type", ct})
				}
			}
		case "urlencoded":
			var parts []string
			for _, kv := range b.URLEncoded {
				if kv.on() {
					parts = append(parts, kv.Key+"="+kv.str())
					r.Form = append(r.Form, [2]string{kv.Key, kv.str()})
				}
			}
			r.Body, r.BodyKind = strings.Join(parts, "&"), "form"
			if r.Form == nil {
				r.Form = [][2]string{}
			}
			if !pmHasHeader(r.Headers, "content-type") {
				r.Headers = append(r.Headers, Header{"Content-Type", "application/x-www-form-urlencoded"})
			}
		case "formdata":
			var parts []formPart
			for _, kv := range b.FormData {
				if !kv.on() {
					continue
				}
				if kv.Type == "file" {
					p := formPart{name: kv.Key, isFile: true, ctype: kv.ContentType}
					w.fileContent(&p, kv.Src, name)
					parts = append(parts, p)
					continue
				}
				parts = append(parts, formPart{name: kv.Key, value: kv.str(), ctype: kv.ContentType})
			}
			bp, boundary := multipartBodyParts(parts)
			r.BodyParts = bp
			var hs []Header
			for _, h := range r.Headers {
				if !strings.EqualFold(h.Name, "content-type") {
					hs = append(hs, h)
				}
			}
			r.Headers = append(hs, Header{"Content-Type", "multipart/form-data; boundary=" + boundary})
		case "graphql":
			if b.GraphQL != nil {
				r.Body = graphQLBody(b.GraphQL.Query + "\n\n" + b.GraphQL.Variables)
				if !pmHasHeader(r.Headers, "content-type") {
					r.Headers = append(r.Headers, Header{"Content-Type", "application/json"})
				}
			}
		case "file":
			r.Skip = "a binary file body: the collection does not hold the file; use brench run --body-file"
			return r
		default:
			r.Skip = "body mode " + b.Mode + " is not supported"
			return r
		}
	}
	auth := inherited
	if pr.Auth != nil && pr.Auth.Type != "inherit" {
		auth = pr.Auth
	}
	if auth != nil {
		w.auth(&r, auth, name)
	}
	for _, e := range it.Event {
		lines := nonEmpty(e.lines())
		if len(lines) == 0 {
			continue
		}
		if e.Listen != "test" {
			w.res.Unsupported = append(w.res.Unsupported, fmt.Sprintf("%s: the %s script (%d %s) was not imported; scripts do not run in brench: %s", name, scriptKind(e.Listen), len(lines), plural3(len(lines), "line", "lines"), firstLines(trimAll(lines), 3)))
			continue
		}
		rest := readScript(lines, &r, "pm.response.json()", "JSON.parse(responseBody)")
		if len(rest) > 0 {
			w.res.Unsupported = append(w.res.Unsupported, fmt.Sprintf("%s: %d test script %s not imported (brench reads variables set from the response and pm.expect / pm.response.to checks on the status, a header, the body, a JSON value or the response time): %s", name, len(rest), plural3(len(rest), "line was", "lines were"), firstLines(rest, 5)))
		}
	}
	return r
}

// auth turns a Postman auth block into headers (or a query parameter).
func (w *pmWalker) auth(r *apiRequest, a *pmAuth, name string) {
	if pmHasHeader(r.Headers, "authorization") && a.Type != "apikey" {
		return // the request sets it itself
	}
	switch a.Type {
	case "noauth", "":
	case "bearer":
		r.Headers = append(r.Headers, Header{"Authorization", "Bearer " + pmAuthValue(a.Bearer, "token")})
	case "basic":
		user, pass := pmAuthValue(a.Basic, "username"), pmAuthValue(a.Basic, "password")
		if strings.Contains(user+pass, "{{") {
			// The credentials are variables: they cannot be base64-encoded now.
			r.Headers = append(r.Headers, Header{"Authorization", "Basic {{$env.BASIC_AUTH}}"})
			w.res.Notes = append(w.res.Notes, name+": basic auth from variables: set BASIC_AUTH to base64 of user:password")
			return
		}
		r.Headers = append(r.Headers, Header{"Authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))})
	case "apikey":
		key, val, in := pmAuthValue(a.APIKey, "key"), pmAuthValue(a.APIKey, "value"), pmAuthValue(a.APIKey, "in")
		if key == "" {
			key = "X-API-Key"
		}
		if in == "query" {
			sep := "?"
			if strings.Contains(r.URL, "?") {
				sep = "&"
			}
			r.URL += sep + url.QueryEscape(key) + "=" + val
			return
		}
		r.Headers = append(r.Headers, Header{key, val})
	case "oauth2":
		tok := pmAuthValue(a.OAuth2, "accessToken")
		if tok == "" {
			tok = "{{$env.TOKEN}}"
		}
		// As Postman sends it: in the header with its prefix (Bearer by
		// default), or as access_token in the query.
		if strings.EqualFold(pmAuthValue(a.OAuth2, "addTokenTo"), "queryParams") {
			sep := "?"
			if strings.Contains(r.URL, "?") {
				sep = "&"
			}
			r.URL += sep + "access_token=" + tok
		} else {
			prefix := pmAuthValue(a.OAuth2, "headerPrefix")
			if prefix == "" {
				prefix = "Bearer"
			}
			r.Headers = append(r.Headers, Header{"Authorization", prefix + " " + tok})
		}
		w.res.Notes = append(w.res.Notes, name+": OAuth 2.0 sends the saved access token; brench does not fetch or refresh tokens")
	default:
		w.res.Unsupported = append(w.res.Unsupported, fmt.Sprintf("%s: auth type %s was not imported (brench turns bearer, basic, API key and OAuth 2.0 tokens into headers); add the header yourself", name, a.Type))
	}
}

func pmHasHeader(hs []Header, name string) bool {
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			return true
		}
	}
	return false
}

// pmRawURL builds the request URL: raw, with path variables (:id) filled
// in and the query taken from the query list (disabled entries left out).
func pmRawURL(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	var u pmURL
	if json.Unmarshal(raw, &u) != nil {
		return ""
	}
	base := u.Raw
	if base == "" {
		host := joinAny(u.Host, ".")
		base = host
		if u.Protocol != "" {
			base = u.Protocol + "://" + host
		}
		if u.Port != "" {
			base += ":" + u.Port
		}
		if p := joinAny(u.Path, "/"); p != "" {
			base += "/" + p
		}
	}
	if i := strings.IndexByte(base, '#'); i >= 0 {
		base = base[:i]
	}
	q := ""
	if i := strings.IndexByte(base, '?'); i >= 0 {
		base, q = base[:i], base[i+1:]
	}
	if u.Query != nil {
		var parts []string
		for _, kv := range u.Query {
			if !kv.on() {
				continue
			}
			if kv.Value == nil {
				parts = append(parts, kv.Key)
			} else {
				parts = append(parts, kv.Key+"="+kv.str())
			}
		}
		q = strings.Join(parts, "&")
	}
	for _, v := range u.Variable {
		if v.Key == "" {
			continue
		}
		segs := strings.Split(base, "/")
		for i, s := range segs {
			if s == ":"+v.Key {
				segs[i] = v.str()
			}
		}
		base = strings.Join(segs, "/")
	}
	if q != "" {
		return base + "?" + q
	}
	return base
}

func joinAny(v any, sep string) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, p := range x {
			parts = append(parts, fmt.Sprint(p))
		}
		return strings.Join(parts, sep)
	}
	return ""
}

// postmanDynamic translates Postman's dynamic variables.
func postmanDynamic(expr string) (string, bool) {
	if out, ok := commonDynamic(expr); ok {
		return out, true
	}
	if out, ok := postmanFake[expr]; ok {
		return out, true
	}
	return "", false
}
