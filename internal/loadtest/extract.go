package loadtest

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Extract sources. A step's extract map is "variable: spec", where spec is
//
//	data.token, items.0.id, items[0].id   a JSON path into the body (the default)
//	items[*].id, items.*.id               every match, as a list: {{index .Vars.ids 0}},
//	                                      {{randItem .Vars.ids}}, {{len .Vars.ids}}
//	header:Location                       a response header
//	cookie:sid                            a cookie the response sets (Set-Cookie)
//	regex:name="csrf" value="([^"]+)"     the first capture group (or the whole
//	                                      match) of a regular expression on the body
type extractKind uint8

const (
	extractJSON extractKind = iota
	extractHeader
	extractCookie
	extractRegex
)

// extractor is one compiled extract rule.
type extractor struct {
	name   string
	kind   extractKind
	path   []string       // JSON path segments
	header string         // canonical header name or cookie name
	re     *regexp.Regexp // extractRegex
	multi  bool           // the JSON path has a * segment: the value is a []string
}

func (x *extractor) needsBody() bool { return x.kind == extractJSON || x.kind == extractRegex }

// parseExtract compiles one extract spec.
func parseExtract(name, spec string) (extractor, error) {
	x := extractor{name: name}
	s := strings.TrimSpace(spec)
	switch {
	case strings.HasPrefix(s, "header:"):
		h := strings.TrimSpace(strings.TrimPrefix(s, "header:"))
		if h == "" {
			return x, fmt.Errorf("extract %q needs a header name, such as header:Location", name)
		}
		x.kind, x.header = extractHeader, http.CanonicalHeaderKey(h)
	case strings.HasPrefix(s, "cookie:"):
		c := strings.TrimSpace(strings.TrimPrefix(s, "cookie:"))
		if c == "" {
			return x, fmt.Errorf("extract %q needs a cookie name, such as cookie:session", name)
		}
		x.kind, x.header = extractCookie, c
	case strings.HasPrefix(s, "regex:"):
		pat := strings.TrimPrefix(strings.TrimLeft(spec, " \t"), "regex:") // keep the pattern byte for byte
		if pat == "" {
			return x, fmt.Errorf("extract %q needs a pattern, such as regex:id=([0-9]+)", name)
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return x, fmt.Errorf("extract %q: bad regular expression: %v", name, err)
		}
		if re.NumSubexp() > 1 {
			return x, fmt.Errorf("extract %q: the pattern has %d capture groups; use one (the value) or none (the whole match), and (?:...) for grouping", name, re.NumSubexp())
		}
		x.kind, x.re = extractRegex, re
	default:
		s = strings.TrimPrefix(strings.TrimPrefix(s, "json:"), ".")
		s = strings.NewReplacer("[", ".", "]", "").Replace(s)
		if s == "" {
			return x, fmt.Errorf("extract %q needs a JSON path such as data.token (or header:, cookie:, regex:)", name)
		}
		for _, p := range strings.Split(s, ".") {
			if p == "" {
				return x, fmt.Errorf("extract %q: empty segment in JSON path %q", name, spec)
			}
			x.path = append(x.path, p)
			x.multi = x.multi || p == "*"
		}
		x.kind = extractJSON
	}
	return x, nil
}

// lookupPath walks decoded JSON along path; numeric segments index arrays.
func lookupPath(v any, path []string) (any, bool) {
	for _, part := range path {
		switch c := v.(type) {
		case map[string]any:
			var ok bool
			if v, ok = c[part]; !ok || v == nil {
				return nil, false
			}
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(c) || c[i] == nil {
				return nil, false
			}
			v = c[i]
		default:
			return nil, false
		}
	}
	return v, true
}

// lookupAll walks decoded JSON along path, where a "*" segment takes every
// element of an array (or every value of an object, in key order), and
// returns every value found, rendered as template text.
func lookupAll(v any, path []string, out []string) []string {
	if len(path) == 0 {
		if v != nil {
			out = append(out, jsonString(v))
		}
		return out
	}
	part, rest := path[0], path[1:]
	if part != "*" {
		next, ok := lookupPath(v, path[:1])
		if !ok {
			return out
		}
		return lookupAll(next, rest, out)
	}
	switch c := v.(type) {
	case []any:
		for _, e := range c {
			out = lookupAll(e, rest, out)
		}
	case map[string]any:
		keys := make([]string, 0, len(c))
		for k := range c {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = lookupAll(c[k], rest, out)
		}
	}
	return out
}

// responseCookie returns the value of the named cookie a response sets.
func responseCookie(h http.Header, name string) (string, bool) {
	for _, line := range h.Values("Set-Cookie") {
		pair, _, _ := strings.Cut(line, ";")
		k, v, ok := strings.Cut(pair, "=")
		if ok && strings.TrimSpace(k) == name {
			return strings.Trim(strings.TrimSpace(v), `"`), true
		}
	}
	return "", false
}
