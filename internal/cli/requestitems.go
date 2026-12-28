package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/importer"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Request items, httpie / xh style, on brench run:
//
//	brench run POST :8080/users name=ada age:=36 tags:='["a"]' q==x X-Api-Key:abc
//
// The positional words are read as: an optional METHOD, the URL, then items.
// They are request items only when every word after the URL parses as one;
// otherwise the old "expected one URL" error stands, so nothing that worked
// before changes meaning.
//
//	Header:value   a header (Name: value)
//	field=value    a string field of a JSON object body
//	field:=json    a raw JSON field (number, bool, null, array, object)
//	field=@file    a string field read from a file
//	field:=@file   a raw JSON field read from a file
//	param==value   a query parameter
//	field@file     a file upload: the body becomes multipart/form-data
//
// Field names may nest, as in httpie: user[name]=ada gives
// {"user":{"name":"ada"}}, tags[]=a appends to a list, items[1]=x sets an
// index, and []=a makes the body a top-level list.
//
// A backslash escapes a separator character (a\:b=1 is the field "a:b",
// a\[b]=1 the field "a[b]").
// ":8080/path" is http://localhost:8080/path, and ":/path" is
// http://localhost/path.

// reqItem is one parsed request item.
type reqItem struct {
	kind  string // header, field, json, query
	key   string
	value string
}

// itemSeparators, longest first at each position.
var itemSeparators = []struct{ sep, kind string }{
	{":=@", "jsonfile"}, {"==", "query"}, {":=", "json"}, {"=@", "file"}, {"=", "field"}, {":", "header"}, {"@", "upload"},
}

// parseReqItem reads one request item, or ok false when s is not one.
func parseReqItem(s string) (it reqItem, ok bool) {
	var key strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) && strings.IndexByte(`:=@\`, s[i+1]) >= 0 {
			key.WriteByte(s[i+1])
			i++
			continue
		}
		for _, sp := range itemSeparators {
			if strings.HasPrefix(s[i:], sp.sep) {
				k, v := key.String(), s[i+len(sp.sep):]
				if k == "" {
					return it, false
				}
				if sp.kind == "header" && !headerToken(k) {
					return it, false
				}
				if sp.kind == "upload" && v == "" {
					return it, false
				}
				if sp.kind == "header" && strings.HasPrefix(v, "//") {
					return it, false // a URL such as http://host, not a header
				}
				return reqItem{sp.kind, k, v}, true
			}
		}
		key.WriteByte(c)
	}
	return it, false
}

// headerToken reports whether s can be a header name that is clearly not a
// host name (no dots) or a path.
func headerToken(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !alnum && strings.IndexByte("-_!#$%&'*+^`|~", c) < 0 {
			return false
		}
	}
	return true
}

// runMethods are the methods a first positional word may name.
var runMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true}

// localShorthand expands :8080/path to http://localhost:8080/path.
func localShorthand(u string) string {
	switch {
	case u == ":":
		return "http://localhost"
	case strings.HasPrefix(u, ":/"):
		return "http://localhost" + u[1:]
	case strings.HasPrefix(u, ":") && len(u) > 1 && u[1] >= '0' && u[1] <= '9':
		return "http://localhost" + u
	}
	return u
}

// applyRequestItems reads the positional words of brench run. It returns
// handled false (and no error) when they are not METHOD URL ITEMS..., so the
// caller keeps its own message.
func (o *runOptions) applyRequestItems(pos []string, readFile func(string) ([]byte, error)) (handled bool, err error) {
	if len(pos) == 0 {
		return false, nil
	}
	method := ""
	if len(pos) >= 2 && runMethods[strings.ToUpper(pos[0])] && (pos[0] == strings.ToUpper(pos[0]) || pos[0] == strings.ToLower(pos[0])) {
		method, pos = strings.ToUpper(pos[0]), pos[1:]
	}
	rawURL, rest := pos[0], pos[1:]
	items := make([]reqItem, 0, len(rest))
	for _, w := range rest {
		it, ok := parseReqItem(w)
		if !ok {
			if method == "" {
				return false, nil
			}
			return true, usagef("%q is not a request item: after METHOD URL, write Header:value, field=value, field:=json, field@file or param==value", w)
		}
		items = append(items, it)
	}
	if method == "" && len(items) == 0 {
		return false, nil
	}
	if o.set["url"] {
		return true, usagef("URL given twice (%q and --url %q)", loadtest.RedactTarget(rawURL), loadtest.RedactTarget(o.url))
	}
	o.url = localShorthand(rawURL)
	if method != "" {
		if o.set["method"] && !strings.EqualFold(o.method, method) {
			return true, usagef("the method is given twice: %s and -X %s; keep one", method, o.method)
		}
		o.method = method
		o.set["method"] = true
	}

	var fields [][2]string // key, raw JSON value
	var query []string
	var form []formField // multipart: every field and upload, in order
	uploads := false
	for _, it := range items {
		if it.kind == "upload" {
			uploads = true
		}
	}
	for _, it := range items {
		switch it.kind {
		case "header":
			o.headers = append(o.headers, it.key+": "+it.value)
			o.set["header"] = true
		case "query":
			query = append(query, url.QueryEscape(it.key)+"="+url.QueryEscape(it.value))
		case "upload":
			path, ctype := it.value, ""
			if p, t, ok := strings.Cut(path, ";type="); ok {
				path, ctype = p, t
			}
			b, err := readFile(path)
			if err != nil {
				return true, usagef("%s@%s: %v", it.key, path, err)
			}
			if ctype == "" {
				ctype = mime.TypeByExtension(filepath.Ext(path))
				if ctype == "" {
					ctype = "application/octet-stream"
				}
			}
			form = append(form, formField{name: unescapeKey(it.key), file: filepath.Base(path), ctype: ctype, value: string(b)})
			o.uploadPaths = append(o.uploadPaths, path)
		case "field", "file":
			v := it.value
			if it.kind == "file" {
				b, err := readFile(v)
				if err != nil {
					return true, usagef("%s=@%s: %v", it.key, v, err)
				}
				v = strings.TrimRight(string(b), "\r\n")
			}
			if uploads {
				form = append(form, formField{name: unescapeKey(it.key), value: v})
				continue
			}
			j, _ := json.Marshal(v)
			fields = append(fields, [2]string{it.key, string(j)})
		case "json", "jsonfile":
			if uploads {
				return true, usagef("%s:=...: a JSON field cannot go in a multipart form (field@file makes the body multipart); send it as %s=TEXT", it.key, it.key)
			}
			v := it.value
			if it.kind == "jsonfile" {
				b, err := readFile(v)
				if err != nil {
					return true, usagef("%s:=@%s: %v", it.key, v, err)
				}
				v = string(b)
			}
			var x any
			if err := json.Unmarshal([]byte(v), &x); err != nil {
				return true, usagef("%s:=%s: not JSON (%v); for a string use %s=%s", it.key, shortArg(v), err, it.key, shortArg(v))
			}
			var buf bytes.Buffer
			if err := json.Compact(&buf, []byte(v)); err != nil {
				return true, usagef("%s:=: %v", it.key, err)
			}
			fields = append(fields, [2]string{it.key, buf.String()})
		}
	}
	if len(query) > 0 {
		sep := "?"
		if strings.Contains(o.url, "?") {
			sep = "&"
		}
		frag := ""
		if i := strings.IndexByte(o.url, '#'); i >= 0 {
			o.url, frag = o.url[:i], o.url[i:]
		}
		o.url += sep + strings.Join(query, "&") + frag
	}
	if len(form) > 0 {
		if o.set["body"] || o.set["body-file"] {
			return true, usagef("field@file items build a multipart body; drop -b/--body-file, or drop the items")
		}
		if o.hasHeader("Content-Type") || o.set["content-type"] {
			return true, usagef("field@file items set Content-Type: multipart/form-data with its boundary; drop the Content-Type header")
		}
		body, boundary := multipartForm(form)
		o.body = body
		o.set["body"] = true
		o.headers = append(o.headers, "Content-Type: multipart/form-data; boundary="+boundary)
		o.set["header"] = true
		if !o.set["method"] {
			o.method = "POST"
			o.set["method"] = true
		}
		return true, nil
	}
	if len(fields) > 0 {
		if o.set["body"] || o.set["body-file"] {
			return true, usagef("field=value items build the JSON body; drop -b/--body-file, or drop the fields")
		}
		body, err := nestedJSON(fields)
		if err != nil {
			return true, usagef("%v", err)
		}
		o.body = body
		o.set["body"] = true
		if !o.set["method"] {
			o.method = "POST" // as httpie: data means POST
			o.set["method"] = true
		}
		if !o.hasHeader("Content-Type") && !o.set["content-type"] {
			o.headers = append(o.headers, "Content-Type: application/json")
			o.set["header"] = true
		}
		if !o.hasHeader("Accept") {
			o.headers = append(o.headers, "Accept: application/json, */*;q=0.5")
			o.set["header"] = true
		}
	}
	return true, nil
}

func (o *runOptions) hasHeader(name string) bool {
	for _, h := range o.headers {
		n, _, _ := strings.Cut(h, ":")
		if strings.EqualFold(strings.TrimSpace(n), name) {
			return true
		}
	}
	return false
}

func shortArg(s string) string {
	if len(s) > 40 {
		return s[:37] + "..."
	}
	return s
}

// curlCommand is the curl command that sends the request brench run would
// send. Unless show, secret header values (Authorization, cookies, API keys,
// tokens) print as a shell variable, "Authorization: Bearer $TOKEN", so the
// command can be pasted with the variable set and never shows the value.
func curlCommand(method, rawURL string, headers map[string]string, body string, show bool) string {
	return curlCommandFiles(method, rawURL, headers, body, show, "", nil)
}

// curlCommandFiles is curlCommand for a request whose body came from
// files: bodyPath is the file the whole body was read from, uploads the
// field@file paths of a multipart body, in order. A multipart body prints
// as -F/--form-string parts (curl picks its own boundary, so the
// Content-Type header is left to curl), with each upload read from its
// file; without the paths, or when the body does not parse, it prints as
// --data-raw with its Content-Type.
func curlCommandFiles(method, rawURL string, headers map[string]string, body string, show bool, bodyPath string, uploads []string) string {
	form, formOK := curlFormArgs(headers, body, uploads)
	var b strings.Builder
	switch {
	case method == "HEAD":
		b.WriteString("curl -I")
	case method == "" || method == "GET" || (method == "POST" && body != ""):
		b.WriteString("curl")
	default:
		b.WriteString("curl -X " + method)
	}
	b.WriteString(" " + shellQuote(rawURL))
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		v := headers[k]
		if formOK && strings.EqualFold(k, "content-type") {
			continue
		}
		if !show && importer.SensitiveHeader(k) && v != "" {
			b.WriteString(" -H " + secretHeaderArg(k, v))
			continue
		}
		b.WriteString(" -H " + shellQuote(k+": "+v))
	}
	switch {
	case formOK:
		b.WriteString(form)
	case bodyPath != "" && body != "":
		b.WriteString(" --data-binary " + shellQuote("@"+bodyPath))
	case body != "":
		b.WriteString(" --data-raw " + shellQuote(body))
	}
	return b.String()
}

// curlFormArgs turns a multipart/form-data body into curl -F and
// --form-string arguments: text fields as --form-string name=value (sent as
// written: no @, < or ;type= parsing), uploads as -F name=@path;type=T
// (plus ;filename=N when the part's file name is not the path's). ok is
// false when the body is not multipart, does not parse, a part cannot be
// written as a curl argument, or an upload has no path.
func curlFormArgs(headers map[string]string, body string, uploads []string) (string, bool) {
	ct := ""
	for k, v := range headers {
		if strings.EqualFold(k, "content-type") {
			ct = v
		}
	}
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		return "", false
	}
	mr := multipart.NewReader(strings.NewReader(body), params["boundary"])
	var b strings.Builder
	files := 0
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false
		}
		name := p.FormName()
		if name == "" || strings.ContainsAny(name, "=\"\r\n") {
			return "", false
		}
		if p.FileName() == "" {
			v, err := io.ReadAll(p)
			if err != nil || len(p.Header) != 1 {
				return "", false // a part with headers of its own: -F cannot say them all
			}
			b.WriteString(" --form-string " + shellQuote(name+"="+string(v)))
			continue
		}
		if files >= len(uploads) {
			return "", false
		}
		path := uploads[files]
		files++
		arg := name + "=@" + curlFormValue(path)
		if t := p.Header.Get("Content-Type"); t != "" {
			// curl reads ;charset=... after type= as part of the type,
			// but not a quoted type: "text/plain;charset=utf-8".
			arg += ";type=" + strings.ReplaceAll(t, "; ", ";")
		}
		if fn := p.FileName(); fn != filepath.Base(path) {
			arg += ";filename=" + curlFormValue(fn)
		}
		b.WriteString(" -F " + shellQuote(arg))
	}
	if files != len(uploads) || b.Len() == 0 {
		return "", false
	}
	return b.String(), true
}

// curlFormValue quotes a -F file name or path that holds ; , or ", as
// curl reads them (@"a;b.txt").
func curlFormValue(s string) string {
	if !strings.ContainsAny(s, ";,\"") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// secretHeaderArg is "Name: scheme $VAR" in double quotes: the shell fills
// the value in from a variable named like brench import names them.
func secretHeaderArg(name, value string) string {
	prefix, varName := "", envVarName(name)
	if scheme, cred, ok := strings.Cut(value, " "); ok && cred != "" && (strings.EqualFold(name, "authorization") || strings.EqualFold(name, "proxy-authorization")) {
		prefix = scheme + " "
		switch strings.ToLower(scheme) {
		case "bearer":
			varName = "TOKEN"
		case "basic":
			varName = "BASIC_AUTH"
		default:
			varName = envVarName(scheme) + "_CREDENTIALS"
		}
	}
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`").Replace
	return `"` + esc(name+": "+prefix) + "$" + varName + `"`
}

func envVarName(s string) string { return importer.EnvName(s) }

// printCurl prints the request(s) cfg describes as curl commands and sends
// nothing: one command, or one per scenario step.
func (a *App) printCurl(cfg models.TestConfig, o runOptions) int {
	show := o.showSecrets
	tmpl := false
	if cfg.Scenario == nil || len(cfg.Scenario.Steps) == 0 {
		// A body read from a file (-b @file, --body-file) is sent as the
		// file holds it: curl reads the same file, so bytes a shell
		// argument cannot carry (NUL) still go out exactly.
		bodyPath := ""
		if o.set["body-file"] {
			bodyPath = o.bodyFile
		} else if p, ok := strings.CutPrefix(o.body, "@"); ok && o.set["body"] && p != "" {
			bodyPath = p
		}
		cmd := curlCommandFiles(cfg.Method, cfg.URL, cfg.Headers, cfg.Body, show, bodyPath, o.uploadPaths)
		fmt.Fprintln(a.stdout, cmd)
		// Only what the command carries: an upload read from its file
		// (its {{ escaped in the body) is not a template.
		tmpl = strings.Contains(cmd, "{{") || bodyPath != "" && strings.Contains(cfg.Body, "{{")
	} else {
		for i, st := range cfg.Scenario.Steps {
			h := map[string]string{}
			for k, v := range cfg.Headers {
				h[k] = v
			}
			for k, v := range st.Headers {
				h[k] = v
			}
			name := st.Name
			if name == "" {
				name = st.Method + " " + st.URL
			}
			fmt.Fprintf(a.stdout, "# step %d: %s\n%s\n", i+1, name, curlCommand(st.Method, st.URL, h, st.Body, show))
			tmpl = tmpl || strings.Contains(st.URL+st.Body+fmt.Sprint(h), "{{")
		}
	}
	if tmpl {
		fmt.Fprintln(a.stderr, "note: brench fills {{...}} templates in per request; curl sends them as written")
	}
	if !show {
		for k := range cfg.Headers {
			if importer.SensitiveHeader(k) {
				fmt.Fprintln(a.stderr, "note: secret headers print as shell variables ($TOKEN ...); --show-secrets prints the values")
				break
			}
		}
	}
	return ExitOK
}

// osReadFile reads files request items name (field=@file); tests replace it.
var osReadFile = os.ReadFile
