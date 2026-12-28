package importer

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Correlation is one value a HAR import chained automatically: a response of
// step From produced it (Spec says where, in extract syntax) and the requests
// listed in Uses sent it back, now as {{.Vars.<Var>}}. Cookie correlations
// have Var "" and Spec "cookie NAME": the scenario's cookie jar carries them.
type Correlation struct {
	Var  string
	Spec string
	From int // 0-based step index
	Uses []string
}

// String is the one-line description shown on stderr and in the YAML header.
func (c Correlation) String() string {
	if c.Var == "" {
		return fmt.Sprintf("%s: set by step %d, sent back by the cookie jar (%s)", c.Spec, c.From+1, strings.Join(c.Uses, ", "))
	}
	return fmt.Sprintf("%s = %s of step %d -> %s", c.Var, c.Spec, c.From+1, strings.Join(c.Uses, ", "))
}

// harResponse is what correlation needs from a recorded response.
type harResponse struct {
	Status      int     `json:"status"`
	RedirectURL string  `json:"redirectURL"`
	Error       string  `json:"_error"` // Chrome: why no response came (net::ERR_BLOCKED_BY_CLIENT)
	ViaWorker   bool    `json:"_fetchedViaServiceWorker"`
	Headers     []harNV `json:"headers"`
	Cookies     []harNV `json:"cookies"`
	Content     struct {
		MimeType string `json:"mimeType"`
		Text     string `json:"text"`
		Encoding string `json:"encoding"`
	} `json:"content"`
}

func (r *harResponse) body() string {
	t := r.Content.Text
	if strings.EqualFold(r.Content.Encoding, "base64") {
		if b, err := base64.StdEncoding.DecodeString(t); err == nil {
			t = string(b)
		}
	}
	if len(t) > 1<<20 {
		return ""
	}
	return t
}

// setCookies returns name -> value of the cookies a response sets.
func (r *harResponse) setCookies() map[string]string {
	out := map[string]string{}
	for _, h := range r.Headers {
		if !strings.EqualFold(h.Name, "set-cookie") {
			continue
		}
		for _, line := range strings.Split(h.Value, "\n") { // some exporters fold them into one value
			pair, _, _ := strings.Cut(line, ";")
			k, v, ok := strings.Cut(pair, "=")
			if k = strings.TrimSpace(k); ok && k != "" {
				out[k] = strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
	}
	if len(out) == 0 {
		for _, c := range r.Cookies {
			if c.Name != "" {
				out[c.Name] = c.Value
			}
		}
	}
	return out
}

// Extractor preference: the most specific wins when one value is found in
// several places of the same response.
const (
	rankJSON = iota
	rankHeader
	rankCookie
	rankRegex
)

type candidate struct {
	value, spec, base string
	rank              int
}

// ignoredResponseHeaders never carry a value worth chaining.
var ignoredResponseHeaders = map[string]bool{
	"date": true, "content-type": true, "content-length": true, "server": true, "cache-control": true,
	"expires": true, "last-modified": true, "vary": true, "connection": true, "keep-alive": true,
	"transfer-encoding": true, "content-encoding": true, "age": true, "via": true, "pragma": true,
	"strict-transport-security": true, "set-cookie": true, "accept-ranges": true, "alt-svc": true,
	"x-content-type-options": true, "x-frame-options": true, "referrer-policy": true,
	"content-security-policy": true, "access-control-allow-origin": true, "access-control-allow-headers": true,
	"access-control-allow-methods": true, "access-control-allow-credentials": true, "access-control-expose-headers": true,
	"report-to": true, "nel": true, "permissions-policy": true, "cross-origin-opener-policy": true,
	"cross-origin-resource-policy": true, "cross-origin-embedder-policy": true, "x-xss-protection": true,
}

// interesting filters out values too short or too common to link safely:
// under 6 characters, booleans, numbers that look like timestamps, dates,
// anything with whitespace, and words: a value shorter than 16 characters
// needs a digit (an id or a token), so "Bearer" or "active" never link.
func interesting(v string) bool {
	if len(v) < 6 || len(v) > 4096 || strings.ContainsAny(v, " \t\r\n") {
		return false
	}
	if len(v) < 16 && !strings.ContainsAny(v, "0123456789") {
		return false
	}
	switch strings.ToLower(v) {
	case "true", "false", "null", "undefined":
		return false
	}
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			if (len(v) == 10 && n > 946684800 && n < 4102444800) || (len(v) == 13 && n > 946684800000 && n < 4102444800000) {
				return false // epoch seconds or milliseconds, 2000..2100
			}
			return true
		}
		return false // fractions are measurements, not ids
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC1123, "2006-01-02"} {
		if _, err := time.Parse(layout, v); err == nil {
			return false
		}
	}
	return true
}

var (
	tagRe  = regexp.MustCompile(`(?is)<(input|meta)\b[^>]*>`)
	attrRe = regexp.MustCompile(`(?s)([A-Za-z_:][-A-Za-z0-9_:.]*)\s*=\s*("([^"]*)"|'([^']*)')`)
)

// candidates lists the values a response hands to the client.
func candidates(r *harResponse) []candidate {
	var out []candidate
	body := r.body()
	if t := strings.TrimSpace(body); strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
		dec := json.NewDecoder(strings.NewReader(t))
		dec.UseNumber()
		var v any
		if dec.Decode(&v) == nil {
			walkJSON(v, nil, &out)
		}
	}
	for _, h := range r.Headers {
		n := strings.ToLower(h.Name)
		if ignoredResponseHeaders[n] || strings.HasPrefix(n, ":") || !interesting(h.Value) {
			continue
		}
		out = append(out, candidate{value: h.Value, spec: "header:" + http.CanonicalHeaderKey(h.Name), base: strings.ToLower(h.Name), rank: rankHeader})
	}
	cookies := r.setCookies()
	names := make([]string, 0, len(cookies))
	for k := range cookies {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if interesting(cookies[k]) {
			out = append(out, candidate{value: cookies[k], spec: "cookie:" + k, base: k, rank: rankCookie})
		}
	}
	if strings.Contains(body, "<") {
		out = append(out, htmlCandidates(body)...)
	}
	return out
}

func walkJSON(v any, path []string, out *[]candidate) {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if k == "" || strings.ContainsAny(k, ".[] ") {
				continue // not addressable with a dot path
			}
			walkJSON(x[k], append(path[:len(path):len(path)], k), out)
		}
	case []any:
		for i, e := range x {
			if i >= 50 {
				break
			}
			walkJSON(e, append(path[:len(path):len(path)], strconv.Itoa(i)), out)
		}
	case string, json.Number:
		s := jsonScalar(x)
		if len(path) == 0 || !interesting(s) {
			return
		}
		// The last named segment, with its parent for generic names
		// (user.id -> user_id).
		var named []string
		for _, p := range path {
			if _, err := strconv.Atoi(p); err != nil {
				named = append(named, p)
			}
		}
		base := ""
		if n := len(named); n > 0 {
			base = named[n-1]
			switch strings.ToLower(base) {
			case "id", "uuid", "key", "value", "token", "code":
				if n > 1 {
					base = named[n-2] + "_" + base
				}
			}
		}
		*out = append(*out, candidate{value: s, spec: strings.Join(path, "."), base: base, rank: rankJSON})
	}
}

func jsonScalar(v any) string {
	if n, ok := v.(json.Number); ok {
		return n.String()
	}
	s, _ := v.(string)
	return s
}

// htmlCandidates finds hidden inputs (CSRF tokens, view state) and meta tags
// such as <meta name="csrf-token" content="...">, with a regex extractor that
// matches the tag as written.
func htmlCandidates(body string) []candidate {
	var out []candidate
	for _, m := range tagRe.FindAllStringSubmatch(body, 200) {
		tag, kind := m[0], strings.ToLower(m[1])
		type attr struct {
			name, val string
			quote     byte
			pos       int
		}
		attrs := map[string]attr{}
		for _, a := range attrRe.FindAllStringSubmatchIndex(tag, -1) {
			name := strings.ToLower(tag[a[2]:a[3]])
			at := attr{name: tag[a[2]:a[3]], quote: tag[a[4]], pos: a[0]}
			if a[6] >= 0 {
				at.val = tag[a[6]:a[7]]
			} else {
				at.val = tag[a[8]:a[9]]
			}
			if _, dup := attrs[name]; !dup {
				attrs[name] = at
			}
		}
		key, valAttr := "name", "value"
		if kind == "meta" {
			valAttr = "content"
		} else if t := strings.ToLower(attrs["type"].val); t != "hidden" && !sensitiveParam(attrs["name"].val) {
			continue
		}
		n, okN := attrs[key]
		v, okV := attrs[valAttr]
		if !okN || !okV || n.val == "" || !interesting(v.val) || strings.Contains(v.val, "&") {
			continue
		}
		q := string(v.quote)
		named := regexp.QuoteMeta(n.name + "=" + string(n.quote) + n.val + string(n.quote))
		valued := regexp.QuoteMeta(v.name+"="+q) + "([^" + q + "]*)" + regexp.QuoteMeta(q)
		pat := named + `[^>]*?` + valued
		if v.pos < n.pos {
			pat = valued + `[^>]*?` + named
		}
		out = append(out, candidate{value: v.val, spec: "regex:" + pat, base: n.val, rank: rankRegex})
	}
	return out
}

// binding is a value from one response, possibly sent back later.
type binding struct {
	candidate
	from int
	name string // variable, given on first use
	uses []string
}

// correlate finds values that a response produced and a later request sent
// back, adds extract rules to the producing steps and replaces the later
// occurrences with {{.Vars.<name>}}. With jar, cookies the recording set are
// left to the scenario's cookie jar: they are taken out of later Cookie
// headers. resps[i] is the recorded response of steps[i]; vias[i] are the
// redirect responses folded into it (their cookies reach the jar while the
// client follows them; values are extracted from resps[i], the response the
// step ends with).
//
// Weighted mode uses the same plain references: the engine does not send a
// step that uses a value before the step extracting it has run on that
// virtual user (it counts the pick as skipped and runs a ready step), and
// extract values live as long as the worker in weighted mode.
func correlate(steps []models.Step, resps []*harResponse, vias [][]*harResponse, jar bool) []Correlation {
	known := map[string]*binding{}
	var order []*binding
	inputs := ""                   // every request sent so far, as recorded
	cookieFrom := map[string]int{} // cookie name -> step that last set it
	cookieUses := map[string]*Correlation{}
	var cookieOrder []string
	used := map[string]bool{}
	for j := range steps {
		st := &steps[j]
		label := fmt.Sprintf("step %d", j+1)
		inputs += "\x00" + st.URL + "\x00" + st.Body
		for _, v := range st.Headers {
			inputs += "\x00" + v
		}
		if jar {
			for k, v := range st.Headers {
				if !strings.EqualFold(k, "cookie") {
					continue
				}
				var kept []string
				for _, pair := range strings.Split(v, ";") {
					name, _, _ := strings.Cut(strings.TrimSpace(pair), "=")
					if from, ok := cookieFrom[name]; ok {
						c := cookieUses[name]
						if c == nil {
							c = &Correlation{Spec: "cookie " + name, From: from}
							cookieUses[name] = c
							cookieOrder = append(cookieOrder, name)
						}
						c.Uses = append(c.Uses, label)
						if !slices.Contains(st.NeedsCookies, name) {
							st.NeedsCookies = append(st.NeedsCookies, name)
						}
						continue
					}
					if p := strings.TrimSpace(pair); p != "" {
						kept = append(kept, p)
					}
				}
				if len(kept) == 0 {
					delete(st.Headers, k)
				} else {
					st.Headers[k] = strings.Join(kept, "; ")
				}
			}
		}
		// Longest first, so a value inside another is not replaced half-way.
		vals := make([]string, 0, len(known))
		for v := range known {
			vals = append(vals, v)
		}
		sort.Slice(vals, func(a, b int) bool {
			if len(vals[a]) != len(vals[b]) {
				return len(vals[a]) > len(vals[b])
			}
			return vals[a] < vals[b]
		})
		for _, v := range vals {
			b := known[v]
			// arg is the template operand for the value, .Vars.x (weighted
			// mode too: see above).
			arg := func() string {
				if b.name == "" {
					b.name = varFor(b.base, used)
					order = append(order, b)
				}
				return ".Vars." + b.name
			}
			ref := func() string { return "{{" + arg() + "}}" }
			qref := func() string { return "{{urlquery " + arg() + "}}" }
			var where []string
			// The host stays fixed (brench checks it before the run), so a
			// path such as a Location of /items/42 keeps its leading slash,
			// /{{slice .Vars.location 1}}, and a full URL on the step's own
			// origin replaces only the path: https://host/{{relpath .Vars.location}}.
			// A value the recording sent unescaped in the URL (a base64
			// token with / or +) stays that way: brench escapes URL template
			// values by default, raw inserts them as written.
			uref := ref
			if url.PathEscape(v) != v || url.QueryEscape(v) != v {
				uref = func() string { return "{{raw " + arg() + "}}" }
			}
			if strings.HasPrefix(v, "/") {
				uref = func() string { return "/{{slice " + arg() + " 1}}" }
			}
			if strings.Contains(v, "://") {
				if s, ok := replaceAbsolute(st.URL, v, func() string { return "{{relpath " + arg() + "}}" }); ok {
					st.URL = s
					where = append(where, "URL")
					st.Name = replaceBounded(st.Name, strings.TrimPrefix(v[len(urlOrigin(v)):], "/"), func() string { return "{" + b.name + "}" }, new(int))
				}
			} else if s, n := replaceValue(st.URL[len(urlOrigin(st.URL)):], v, uref, qref); n > 0 {
				// only after the origin: a value in the host or port stays
				// as recorded (brench refuses a host from a template)
				st.URL = urlOrigin(st.URL) + s
				where = append(where, "URL")
				// The step name came from the recorded path: show the variable.
				st.Name = replaceBounded(st.Name, strings.TrimPrefix(v, "/"), func() string { return "{" + b.name + "}" }, new(int))
			}
			hnames := make([]string, 0, len(st.Headers))
			for k := range st.Headers {
				hnames = append(hnames, k)
			}
			sort.Strings(hnames)
			for _, k := range hnames {
				if s, n := replaceValue(st.Headers[k], v, ref, nil); n > 0 {
					st.Headers[k] = s
					where = append(where, "header "+k)
				}
			}
			trimmed := strings.TrimSpace(st.Body)
			isJSON := strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
			if st.Body != "" && (!isJSON || !strings.ContainsAny(v, `"\`)) {
				var q func() string
				if !isJSON {
					q = qref // form bodies are URL-encoded
				}
				if s, n := replaceValue(st.Body, v, ref, q); n > 0 {
					st.Body = s
					where = append(where, "body")
				}
			}
			if len(where) > 0 {
				b.uses = append(b.uses, label+" "+strings.Join(where, ", "))
			}
		}
		if jar && j < len(vias) {
			for _, v := range vias[j] {
				for name := range v.setCookies() {
					cookieFrom[name] = j
				}
			}
		}
		r := resps[j]
		if r == nil {
			continue
		}
		for _, c := range candidates(r) {
			if strings.Contains(inputs, c.value) {
				continue // the client sent it first: an input, not a server value
			}
			if old, ok := known[c.value]; ok && old.from == j && old.rank <= c.rank {
				continue
			}
			known[c.value] = &binding{candidate: c, from: j}
		}
		if jar {
			for name := range r.setCookies() {
				cookieFrom[name] = j
			}
		}
	}
	var out []Correlation
	for _, b := range order {
		st := &steps[b.from]
		if st.Extract == nil {
			st.Extract = map[string]string{}
		}
		st.Extract[b.name] = b.spec
		out = append(out, Correlation{Var: b.name, Spec: b.spec, From: b.from, Uses: b.uses})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].From < out[b].From })
	for _, name := range cookieOrder {
		out = append(out, *cookieUses[name])
	}
	return out
}

// varFor turns a field, header or cookie name into a unique template variable.
func varFor(base string, used map[string]bool) string {
	var b strings.Builder
	for _, c := range base {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_':
			b.WriteRune(c)
		default:
			b.WriteByte('_')
		}
	}
	n := strings.Trim(b.String(), "_")
	if n == "" {
		n = "value"
	}
	if n[0] >= '0' && n[0] <= '9' {
		n = "v_" + n
	}
	name := n
	for i := 2; used[name]; i++ {
		name = fmt.Sprintf("%s_%d", n, i)
	}
	used[name] = true
	return name
}

// urlOrigin is the scheme://host[:port] prefix of an absolute URL, or "".
func urlOrigin(s string) string {
	i := strings.Index(s, "://")
	if i <= 0 {
		return ""
	}
	if j := strings.IndexAny(s[i+3:], "/?#"); j >= 0 {
		return s[:i+3+j]
	}
	return s
}

// replaceAbsolute replaces an absolute URL value v that names a path on
// rawURL's own origin (scheme and host compared without case): rawURL is
// origin + path of v + the rest, and becomes origin + "/" + ref() + the
// rest. A value on another host, or one that is not a prefix of the URL's
// path at a boundary, is left alone: the step keeps its recorded host.
func replaceAbsolute(rawURL, v string, ref func() string) (string, bool) {
	vo, uo := urlOrigin(v), urlOrigin(rawURL)
	if vo == "" || uo == "" || !strings.EqualFold(vo, uo) {
		return rawURL, false
	}
	vrest, rest := v[len(vo):], rawURL[len(uo):]
	if len(vrest) < 2 || vrest[0] != '/' || !strings.HasPrefix(rest, vrest) {
		return rawURL, false
	}
	tail := rest[len(vrest):]
	if tail != "" && !strings.ContainsRune("?#&/", rune(tail[0])) {
		return rawURL, false // /items/42 inside /items/421
	}
	return uo + "/" + ref() + tail, true
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// replaceValue replaces whole occurrences of v in s with ref(): an occurrence
// glued to more letters or digits (abc123 inside xabc1234) is a different
// value and stays. With qref, the URL-encoded form of v is replaced too.
func replaceValue(s, v string, ref, qref func() string) (string, int) {
	n := 0
	s = replaceBounded(s, v, ref, &n)
	if qref != nil {
		if e := url.QueryEscape(v); e != v {
			s = replaceBounded(s, e, qref, &n)
		}
	}
	return s, n
}

// replaceBounded replaces whole occurrences of v outside template actions:
// text inside {{ }} (a weighted-mode fallback holding a longer recorded value)
// is never rewritten.
func replaceBounded(s, v string, ref func() string, n *int) string {
	if v == "" || !strings.Contains(s, v) {
		return s
	}
	if !strings.Contains(s, "{{") {
		return replaceText(s, v, ref, n)
	}
	var b strings.Builder
	for {
		i := strings.Index(s, "{{")
		j := -1
		if i >= 0 {
			j = strings.Index(s[i:], "}}")
		}
		if j < 0 {
			b.WriteString(replaceText(s, v, ref, n))
			return b.String()
		}
		b.WriteString(replaceText(s[:i], v, ref, n))
		b.WriteString(s[i : i+j+2])
		s = s[i+j+2:]
	}
}

func replaceText(s, v string, ref func() string, n *int) string {
	if !strings.Contains(s, v) {
		return s
	}
	var b strings.Builder
	for {
		i := strings.Index(s, v)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		end := i + len(v)
		okStart := i == 0 || !isWordByte(v[0]) || !isWordByte(s[i-1])
		okEnd := end == len(s) || !isWordByte(v[len(v)-1]) || !isWordByte(s[end])
		if okStart && okEnd {
			b.WriteString(s[:i])
			b.WriteString(ref())
			*n++
		} else {
			b.WriteString(s[:end])
		}
		s = s[end:]
	}
}

var (
	uuidRe     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	hexIDRe    = regexp.MustCompile(`^[0-9a-fA-F]{16,}$`)
	tokenishRe = regexp.MustCompile(`^[A-Za-z0-9_\-.~+/=]{24,}$`)
)

// idLike reports whether v looks made by a server for one session: a UUID,
// a long hex id, or a long token mixing letters and digits.
func idLike(v string) bool {
	if !interesting(v) || strings.Contains(v, "{{") || strings.Contains(v, "${") {
		return false
	}
	if uuidRe.MatchString(v) || hexIDRe.MatchString(v) {
		return true
	}
	if tokenishRe.MatchString(v) && strings.ContainsAny(v, "0123456789") && strings.IndexFunc(v, func(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }) >= 0 {
		return !strings.Contains(v, ".") || strings.Count(v, ".") == 2 // a JWT has two dots; a host name or file name more or fewer
	}
	return false
}

// unchainedValues lists values in the steps' URLs (path segments, query
// values) that look made by a server but are sent as recorded: no recorded
// response held them, so correlation could not chain them. At most 5.
func unchainedValues(steps []models.Step) []string {
	var out []string
	seen := map[string]bool{}
	for i, st := range steps {
		u, err := url.Parse(st.URL)
		if err != nil {
			continue
		}
		var vals []string
		for _, seg := range strings.Split(u.EscapedPath(), "/") {
			if s, err := url.PathUnescape(seg); err == nil {
				vals = append(vals, s)
			}
		}
		for _, vs := range u.Query() {
			vals = append(vals, vs...)
		}
		for _, v := range vals {
			if seen[v] || !idLike(v) {
				continue
			}
			seen[v] = true
			out = append(out, fmt.Sprintf("step %d (%s) sends %s as recorded: it looks made by the server, but no recorded response holds it. If it changes per session, add an extract rule to the step whose response returns it and use {{.Vars.NAME}} here, or take it from a --data column", i+1, st.Name, shortValue(v)))
			if len(out) == 5 {
				return out
			}
		}
	}
	return out
}

func shortValue(v string) string {
	if len(v) > 16 {
		return v[:12] + "..."
	}
	return v
}
