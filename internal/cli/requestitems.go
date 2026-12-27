package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/importer"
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
//
// A backslash escapes a separator character (a\:b=1 is the field "a:b").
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
	{":=@", "jsonfile"}, {"==", "query"}, {":=", "json"}, {"=@", "file"}, {"=", "field"}, {":", "header"},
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
			return true, usagef("%q is not a request item: after METHOD URL, write Header:value, field=value, field:=json or param==value", w)
		}
		items = append(items, it)
	}
	if method == "" && len(items) == 0 {
		return false, nil
	}
	if o.set["url"] {
		return true, usagef("URL given twice (%q and --url %q)", rawURL, o.url)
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
	for _, it := range items {
		switch it.kind {
		case "header":
			o.headers = append(o.headers, it.key+": "+it.value)
			o.set["header"] = true
		case "query":
			query = append(query, url.QueryEscape(it.key)+"="+url.QueryEscape(it.value))
		case "field", "file":
			v := it.value
			if it.kind == "file" {
				b, err := readFile(v)
				if err != nil {
					return true, usagef("%s=@%s: %v", it.key, v, err)
				}
				v = strings.TrimRight(string(b), "\r\n")
			}
			j, _ := json.Marshal(v)
			fields = append(fields, [2]string{it.key, string(j)})
		case "json", "jsonfile":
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
	if len(fields) > 0 {
		if o.set["body"] || o.set["body-file"] {
			return true, usagef("field=value items build the JSON body; drop -b/--body-file, or drop the fields")
		}
		var b strings.Builder
		b.WriteByte('{')
		seen := map[string]int{}
		for _, f := range fields {
			seen[f[0]]++
		}
		for k, n := range seen {
			if n > 1 {
				return true, usagef("field %q is given %d times", k, n)
			}
		}
		for i, f := range fields {
			if i > 0 {
				b.WriteByte(',')
			}
			k, _ := json.Marshal(f[0])
			b.Write(k)
			b.WriteByte(':')
			b.WriteString(f[1])
		}
		b.WriteByte('}')
		o.body = b.String()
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
		if !show && importer.SensitiveHeader(k) && v != "" {
			b.WriteString(" -H " + secretHeaderArg(k, v))
			continue
		}
		b.WriteString(" -H " + shellQuote(k+": "+v))
	}
	if body != "" {
		b.WriteString(" --data-raw " + shellQuote(body))
	}
	return b.String()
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

func envVarName(s string) string {
	var b strings.Builder
	for _, c := range strings.ToUpper(s) {
		if c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteRune(c)
		} else {
			b.WriteByte('_')
		}
	}
	n := strings.Trim(b.String(), "_")
	if n == "" || n[0] >= '0' && n[0] <= '9' {
		n = "SECRET_" + n
	}
	return n
}

// printCurl prints the request(s) cfg describes as curl commands and sends
// nothing: one command, or one per scenario step.
func (a *App) printCurl(cfg models.TestConfig, show bool) int {
	tmpl := false
	if cfg.Scenario == nil || len(cfg.Scenario.Steps) == 0 {
		fmt.Fprintln(a.stdout, curlCommand(cfg.Method, cfg.URL, cfg.Headers, cfg.Body, show))
		tmpl = strings.Contains(cfg.URL+cfg.Body+fmt.Sprint(cfg.Headers), "{{")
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
