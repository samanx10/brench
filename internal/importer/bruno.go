package importer

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
)

// BrunoOptions controls `brench import bruno`.
type BrunoOptions struct {
	APIOptions
	// Env names an environment in the collection's environments/ folder.
	Env string
	// Folder imports only the requests under this folder.
	Folder string
}

// bruFile is a parsed .bru file: its blocks by name ("meta", "get",
// "headers", "body:json" ...). Dictionary blocks keep their lines; text
// blocks keep their text.
type bruFile struct {
	blocks map[string]string
	order  []string
}

var bruBlockStart = regexp.MustCompile(`^([A-Za-z][\w:-]*)\s*([{\[])\s*$`)

// parseBru reads the Bru markup: name { ... } blocks whose content is
// indented by two spaces, closed by } (or ]) at the start of a line.
func parseBru(text string) (bruFile, error) {
	f := bruFile{blocks: map[string]string{}}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if strings.TrimSpace(l) == "" {
			continue
		}
		m := bruBlockStart.FindStringSubmatch(strings.TrimRight(l, " \t"))
		if m == nil {
			return f, fmt.Errorf("line %d: want a block such as meta { or get {, got %q", i+1, strings.TrimSpace(l))
		}
		closing := "}"
		if m[2] == "[" {
			closing = "]"
		}
		var body []string
		j := i + 1
		for ; j < len(lines) && strings.TrimRight(lines[j], " \t") != closing; j++ {
			body = append(body, strings.TrimPrefix(lines[j], "  "))
		}
		if j == len(lines) {
			return f, fmt.Errorf("line %d: block %s is not closed", i+1, m[1])
		}
		f.blocks[m[1]] = strings.Join(body, "\n")
		f.order = append(f.order, m[1])
		i = j
	}
	return f, nil
}

// dict reads a dictionary block: name: value lines. Disabled entries
// (~name) are left out.
func (f bruFile) dict(name string) []Header {
	var out []Header
	for _, l := range strings.Split(f.blocks[name], "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "~") {
			continue
		}
		k, v, ok := strings.Cut(t, ":")
		if !ok {
			continue
		}
		out = append(out, Header{strings.TrimSpace(k), strings.TrimSpace(v)})
	}
	return out
}

func (f bruFile) get(block, key string) string {
	for _, kv := range f.dict(block) {
		if kv.Name == key {
			return kv.Value
		}
	}
	return ""
}

func (f bruFile) has(name string) bool { _, ok := f.blocks[name]; return ok }

var bruMethods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

// ImportBruno reads a Bruno collection folder (bruno.json and .bru files),
// with an environment from environments/NAME.bru.
func ImportBruno(dir string, o BrunoOptions) (APIResult, error) {
	var res APIResult
	st, err := os.Stat(dir)
	if err != nil {
		return res, err
	}
	if !st.IsDir() {
		if strings.HasSuffix(strings.ToLower(dir), ".bru") {
			return res, fmt.Errorf("pass the collection folder (the one with bruno.json), not one .bru file")
		}
		return res, fmt.Errorf("pass the collection folder (the one with bruno.json)")
	}
	if _, err := os.Stat(filepath.Join(dir, "bruno.json")); err != nil {
		res.Notes = append(res.Notes, "no bruno.json in "+filepath.Base(dir)+": reading its .bru files anyway")
	}
	vs := &varSet{values: map[string]string{}, private: map[string]bool{}, dynamic: postmanDynamic}

	// Collection-level headers, auth and variables.
	var coll bruFile
	if b, err := os.ReadFile(filepath.Join(dir, "collection.bru")); err == nil {
		if coll, err = parseBru(string(b)); err != nil {
			return res, fmt.Errorf("collection.bru: %v", err)
		}
		for _, kv := range coll.dict("vars:pre-request") {
			vs.values[kv.Name] = kv.Value
		}
		for _, s := range []string{"script:pre-request", "script:post-response", "tests"} {
			if strings.TrimSpace(coll.blocks[s]) != "" {
				res.Unsupported = append(res.Unsupported, "collection.bru: the "+s+" block was not imported; scripts do not run in brench")
			}
		}
	}

	// Environments.
	envDir := filepath.Join(dir, "environments")
	var envs []string
	if ents, err := os.ReadDir(envDir); err == nil {
		for _, e := range ents {
			if n, ok := strings.CutSuffix(e.Name(), ".bru"); ok && !e.IsDir() {
				envs = append(envs, n)
			}
		}
	}
	sort.Strings(envs)
	if len(envs) > 0 {
		vs.envHint = "environments: " + strings.Join(envs, ", ")
	}
	if o.Env != "" {
		found := false
		for _, e := range envs {
			if e == o.Env {
				found = true
			}
		}
		if !found {
			if len(envs) == 0 {
				return res, fmt.Errorf("--env %s: the collection has no environments/ folder", o.Env)
			}
			msg := fmt.Sprintf("--env %s: no such environment (%s)", o.Env, strings.Join(envs, ", "))
			if s := flagx.Suggest(o.Env, envs); len(s) > 0 {
				msg += "; did you mean " + s[0] + "?"
			}
			return res, fmt.Errorf("%s", msg)
		}
		b, err := os.ReadFile(filepath.Join(envDir, o.Env+".bru"))
		if err != nil {
			return res, err
		}
		ef, err := parseBru(string(b))
		if err != nil {
			return res, fmt.Errorf("environments/%s.bru: %v", o.Env, err)
		}
		for _, kv := range ef.dict("vars") {
			vs.values[kv.Name] = kv.Value
		}
		secrets := 0
		for _, l := range strings.Split(ef.blocks["vars:secret"], "\n") {
			n := strings.Trim(strings.TrimSpace(l), ",")
			if n == "" || strings.HasPrefix(n, "~") {
				continue
			}
			vs.private[n] = true // Bruno keeps the value outside the file
			delete(vs.values, n)
			secrets++
		}
		if secrets > 0 {
			res.Notes = append(res.Notes, "secret environment variables are never written out: they became ${env:NAME} placeholders")
		}
	}
	if !o.ShowSecrets {
		for k := range vs.values {
			if sensitiveParam(k) {
				vs.private[k] = true
			}
		}
	}

	var reqs []apiRequest
	var paths [][]string
	if err := brunoWalk(dir, nil, coll, &reqs, &paths, &res); err != nil {
		return res, err
	}
	if o.Folder != "" {
		f := strings.ToLower(strings.Trim(filepath.ToSlash(o.Folder), "/"))
		var kept []apiRequest
		folders := map[string]bool{}
		for i, r := range reqs {
			p := strings.ToLower(strings.Join(paths[i], "/"))
			if p != "" {
				folders[strings.Join(paths[i], "/")] = true
			}
			if p == f || strings.HasPrefix(p+"/", f+"/") {
				kept = append(kept, r)
			}
		}
		if len(kept) == 0 {
			var list []string
			for k := range folders {
				list = append(list, k)
			}
			sort.Strings(list)
			msg := fmt.Sprintf("--folder %s: no such folder", o.Folder)
			if len(list) > 0 {
				msg += " (" + strings.Join(list, ", ") + ")"
			}
			return res, fmt.Errorf("%s", msg)
		}
		reqs = kept
	}
	if len(reqs) == 0 {
		return res, fmt.Errorf("no .bru requests found in %s", filepath.Base(dir))
	}
	for i := range reqs {
		reqs[i].Where = fmt.Sprintf("request %d (%s)", i+1, reqs[i].Name)
	}
	out, err := apiBuild(reqs, vs, o.APIOptions)
	out.Notes = append(res.Notes, out.Notes...)
	out.Unsupported = append(res.Unsupported, out.Unsupported...)
	return out, err
}

type bruEntry struct {
	seq  int
	name string
	file string
	f    bruFile
}

// brunoWalk adds the requests in dir (by seq, then name), then those in
// its sub-folders (by folder seq, then name).
func brunoWalk(dir string, path []string, coll bruFile, reqs *[]apiRequest, paths *[][]string, res *APIResult) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var files, folders []bruEntry
	for _, e := range ents {
		n := e.Name()
		full := filepath.Join(dir, n)
		if e.IsDir() {
			if len(path) == 0 && (n == "environments" || strings.HasPrefix(n, ".") || n == "node_modules") {
				continue
			}
			seq, name := 1<<30, n
			if b, err := os.ReadFile(filepath.Join(full, "folder.bru")); err == nil {
				if ff, err := parseBru(string(b)); err == nil {
					if s, err := strconv.Atoi(ff.get("meta", "seq")); err == nil {
						seq = s
					}
					if v := ff.get("meta", "name"); v != "" {
						name = v
					}
				}
			}
			folders = append(folders, bruEntry{seq: seq, name: name, file: full})
			continue
		}
		if !strings.HasSuffix(n, ".bru") || n == "collection.bru" || n == "folder.bru" {
			continue
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		f, err := parseBru(string(b))
		if err != nil {
			rel := strings.Join(append(append([]string(nil), path...), n), "/")
			res.Skipped = append(res.Skipped, Skipped{rel, err.Error()})
			continue
		}
		seq := 1 << 30
		if s, err := strconv.Atoi(f.get("meta", "seq")); err == nil {
			seq = s
		}
		name := f.get("meta", "name")
		if name == "" {
			name = strings.TrimSuffix(n, ".bru")
		}
		files = append(files, bruEntry{seq, name, n, f})
	}
	less := func(l []bruEntry) func(i, j int) bool {
		return func(i, j int) bool {
			if l[i].seq != l[j].seq {
				return l[i].seq < l[j].seq
			}
			return l[i].name < l[j].name
		}
	}
	sort.SliceStable(files, less(files))
	sort.SliceStable(folders, less(folders))
	for _, e := range files {
		name := e.name
		if len(path) > 0 {
			name = strings.Join(path, " / ") + " / " + name
		}
		r := brunoRequest(e.f, coll, name, res)
		*reqs = append(*reqs, r)
		*paths = append(*paths, path)
	}
	for _, d := range folders {
		if err := brunoWalk(d.file, append(append([]string(nil), path...), d.name), coll, reqs, paths, res); err != nil {
			return err
		}
	}
	return nil
}

var bruHeaderRef = regexp.MustCompile(`^res\.(?:headers\[["']([^"']+)["']\]|headers\.([\w-]+)|getHeader\(["']([^"']+)["']\))$`)

var bruEnvRef = regexp.MustCompile(`\{\{\s*process\.env\.([A-Za-z_][A-Za-z0-9_]*)\s*\}\}`)

func brunoRequest(f bruFile, coll bruFile, name string, res *APIResult) apiRequest {
	r := apiRequest{Name: name}
	fix := func(s string) string { return bruEnvRef.ReplaceAllString(s, "{{$$env.$1}}") }
	switch t := f.get("meta", "type"); t {
	case "", "http":
	case "graphql":
	default:
		r.Skip = "request type " + t + " is not supported"
		return r
	}
	method := ""
	for _, m := range bruMethods {
		if f.has(m) {
			method = m
		}
	}
	if method == "" {
		r.Skip = "no method block (get {, post { ...)"
		return r
	}
	r.Method = strings.ToUpper(method)
	r.URL = fix(f.get(method, "url"))
	// Path parameters (:id) and the query block.
	for _, kv := range f.dict("params:path") {
		r.URL = strings.ReplaceAll(r.URL, "/:"+kv.Name, "/"+fix(kv.Value))
	}
	if q := f.dict("params:query"); len(q) > 0 {
		base, _, _ := strings.Cut(r.URL, "?")
		var parts []string
		for _, kv := range q {
			parts = append(parts, kv.Name+"="+fix(kv.Value))
		}
		r.URL = base + "?" + strings.Join(parts, "&")
	}
	for _, kv := range coll.dict("headers") {
		r.Headers = append(r.Headers, Header{kv.Name, fix(kv.Value)})
	}
	for _, kv := range f.dict("headers") {
		r.Headers = append(r.Headers, Header{kv.Name, fix(kv.Value)})
	}
	setCT := func(ct string) {
		if !pmHasHeader(r.Headers, "content-type") {
			r.Headers = append(r.Headers, Header{"Content-Type", ct})
		}
	}
	switch mode := f.get(method, "body"); mode {
	case "", "none":
	case "json":
		r.Body = fix(strings.TrimSpace(f.blocks["body:json"]))
		setCT("application/json")
	case "text":
		r.Body = fix(strings.TrimSpace(f.blocks["body:text"]))
		setCT("text/plain")
	case "xml":
		r.Body = fix(strings.TrimSpace(f.blocks["body:xml"]))
		setCT("application/xml")
	case "formUrlEncoded", "form-urlencoded":
		var parts []string
		for _, kv := range f.dict("body:form-urlencoded") {
			parts = append(parts, kv.Name+"="+fix(kv.Value))
		}
		r.Body, r.BodyKind = strings.Join(parts, "&"), "form"
		setCT("application/x-www-form-urlencoded")
	case "graphql":
		r.Body = graphQLBody(f.blocks["body:graphql"] + "\n\n" + f.blocks["body:graphql:vars"])
		setCT("application/json")
	default:
		r.Skip = "body mode " + mode + " is not supported (json, text, xml, form-urlencoded and graphql are)"
		return r
	}
	auth, src := f.get(method, "auth"), f
	if auth == "inherit" {
		auth, src = coll.get("auth", "mode"), coll
	}
	switch auth {
	case "", "none", "inherit":
	case "bearer":
		r.Headers = append(r.Headers, Header{"Authorization", "Bearer " + fix(src.get("auth:bearer", "token"))})
	case "basic":
		u, p := src.get("auth:basic", "username"), src.get("auth:basic", "password")
		if strings.Contains(u+p, "{{") {
			r.Headers = append(r.Headers, Header{"Authorization", "Basic {{$env.BASIC_AUTH}}"})
			res.Notes = append(res.Notes, name+": basic auth from variables: set BASIC_AUTH to base64 of user:password")
		} else {
			r.Headers = append(r.Headers, Header{"Authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte(u+":"+p))})
		}
	case "apikey":
		k, v := src.get("auth:apikey", "key"), fix(src.get("auth:apikey", "value"))
		if src.get("auth:apikey", "placement") == "queryparams" {
			sep := "?"
			if strings.Contains(r.URL, "?") {
				sep = "&"
			}
			r.URL += sep + k + "=" + v
		} else {
			r.Headers = append(r.Headers, Header{k, v})
		}
	default:
		res.Unsupported = append(res.Unsupported, fmt.Sprintf("%s: auth mode %s was not imported (brench turns bearer, basic and API key auth into headers)", name, auth))
	}
	// Values set from the response, and assertions.
	for _, kv := range f.dict("vars:post-response") {
		v := strings.TrimSpace(kv.Value)
		if p, ok := strings.CutPrefix(v, "res.body"); ok {
			if spec := jsonPathSpec(p); spec != "" {
				if r.Sets == nil {
					r.Sets = map[string]string{}
				}
				r.Sets[kv.Name] = spec
				continue
			}
		}
		if m := bruHeaderRef.FindStringSubmatch(v); m != nil {
			if r.Sets == nil {
				r.Sets = map[string]string{}
			}
			r.Sets[kv.Name] = "header:" + m[1] + m[2] + m[3]
			continue
		}
		res.Unsupported = append(res.Unsupported, fmt.Sprintf("%s: post-response variable %s = %s was not imported (brench reads res.body.PATH and res.headers.NAME)", name, kv.Name, v))
	}
	for _, kv := range f.dict("assert") {
		if kv.Name == "res.status" {
			if f := strings.Fields(kv.Value); len(f) == 2 && (f[0] == "eq" || f[0] == "==") {
				if _, err := strconv.Atoi(f[1]); err == nil {
					r.Status = f[1]
					continue
				}
			}
		}
		res.Unsupported = append(res.Unsupported, fmt.Sprintf("%s: assertion %s: %s was not imported (brench reads res.status: eq N; add check: rules for the rest)", name, kv.Name, kv.Value))
	}
	if t := strings.TrimSpace(f.blocks["script:post-response"]); t != "" {
		if rest := readScript(strings.Split(t, "\n"), &r, "res.body", "res.getBody()"); len(rest) > 0 {
			res.Unsupported = append(res.Unsupported, fmt.Sprintf("%s: %d post-response script %s not imported: %s", name, len(rest), plural3(len(rest), "line was", "lines were"), firstLines(rest, 2)))
		}
	}
	if t := strings.TrimSpace(f.blocks["tests"]); t != "" {
		if rest := readScript(strings.Split(t, "\n"), &r, "res.body", "res.getBody()"); len(rest) > 0 {
			res.Unsupported = append(res.Unsupported, fmt.Sprintf("%s: %d test %s not imported: %s", name, len(rest), plural3(len(rest), "line was", "lines were"), firstLines(rest, 2)))
		}
	}
	if t := strings.TrimSpace(f.blocks["script:pre-request"]); t != "" {
		res.Unsupported = append(res.Unsupported, name+": the pre-request script was not imported; scripts do not run in brench")
	}
	if len(f.dict("vars:pre-request")) > 0 {
		for _, kv := range f.dict("vars:pre-request") {
			// Request variables: plain values, filled in like the others.
			r.URL = strings.ReplaceAll(r.URL, "{{"+kv.Name+"}}", kv.Value)
			r.Body = strings.ReplaceAll(r.Body, "{{"+kv.Name+"}}", kv.Value)
			for i := range r.Headers {
				r.Headers[i].Value = strings.ReplaceAll(r.Headers[i].Value, "{{"+kv.Name+"}}", kv.Value)
			}
		}
	}
	return r
}
