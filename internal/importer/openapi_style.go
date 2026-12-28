package importer

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// Object-valued parameters are serialized by their style, as OpenAPI 3
// defines it (Parameter Object, "Style Examples"), for {"min": 5, "max": 9}:
//
//	query  form, explode (the default)  min=5&max=9
//	query  form, explode: false         deep=min,5,max,9
//	query  deepObject                   deep[min]=5&deep[max]=9
//	path, header  simple                min,5,max,9 (explode: min=5,max=9)
//	cookie  form                        deep=min,5,max,9
//
// They were written as JSON (deep={"min":5,"max":9}), which no server
// following the spec reads. A parameter described by content (a media
// type) is still JSON.

// objectParam returns the parameter's value as key/value pairs when it is
// an object and the parameter has no content (media type).
func (s *spec) objectParam(pm *omap, overrides map[string]string) ([][2]string, bool) {
	if _, given := overrides[fmt.Sprint(pm.get("name"))]; given {
		return nil, false
	}
	if pm.get("content") != nil {
		return nil, false
	}
	var v any
	if ex, ok := s.example(pm); ok {
		v = ex
	} else if schema := s.obj(pm.get("schema")); schema != nil {
		for _, f := range []string{"example", "default"} {
			if x, ok := schema.m[f]; ok && v == nil {
				v = x
			}
		}
		if ex, ok := schema.get("examples").([]any); ok && len(ex) > 0 && v == nil {
			v = ex[0]
		}
		if v == nil && schema.get("type") == "object" && s.gen != nil {
			v, _ = s.gen.value(schema, 0)
		}
	}
	v = s.deref(v)
	var keys []string
	var get func(string) any
	switch o := v.(type) {
	case *omap:
		keys, get = o.keys, o.get
	case map[string]any:
		for k := range o {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		get = func(k string) any { return o[k] }
	default:
		return nil, false
	}
	pairs := make([][2]string, 0, len(keys))
	for _, k := range keys {
		x := get(k)
		str, ok := scalarString(x)
		if !ok {
			b, err := json.Marshal(x)
			if err != nil {
				return nil, false
			}
			str = string(b)
		}
		pairs = append(pairs, [2]string{k, str})
	}
	return pairs, true
}

// writeObjectParam writes an object parameter into the URL, query or
// headers in its style.
func (s *spec) writeObjectParam(name, in string, pm *omap, pairs [][2]string, u *string, query *[]string, st *models.Step) {
	style, _ := pm.get("style").(string)
	explode, set := pm.get("explode").(bool)
	if !set {
		explode = style == "" && in == "query" || style == "form" || style == "deepObject"
	}
	// flatEsc joins the pairs with kv and sep, escaping each key and value
	// (not the delimiters: min,5,max,9 is what the style says, not
	// min%2C5%2Cmax%2C9).
	flatEsc := func(kv, sep string, esc func(string) string) string {
		parts := make([]string, 0, len(pairs))
		for _, p := range pairs {
			parts = append(parts, esc(p[0])+kv+esc(p[1]))
		}
		return strings.Join(parts, sep)
	}
	flat := func(kv, sep string) string { return flatEsc(kv, sep, func(s string) string { return s }) }
	switch in {
	case "query":
		switch {
		case style == "deepObject":
			for _, p := range pairs {
				*query = append(*query, url.QueryEscape(name+"["+p[0]+"]")+"="+url.QueryEscape(EscapeEnv(p[1])))
			}
		case explode:
			for _, p := range pairs {
				*query = append(*query, url.QueryEscape(p[0])+"="+url.QueryEscape(EscapeEnv(p[1])))
			}
		default:
			sep := delimiter(style)
			qe := func(s string) string { return url.QueryEscape(EscapeEnv(s)) }
			*query = append(*query, url.QueryEscape(name)+"="+flatEsc(sep, sep, qe))
		}
	case "path":
		v := flatEsc(",", ",", url.PathEscape)
		if explode {
			v = flatEsc("=", ",", url.PathEscape)
		}
		*u = strings.ReplaceAll(*u, "{"+name+"}", v)
	case "header":
		v := flat(",", ",")
		if explode {
			v = flat("=", ",")
		}
		st.Headers[name] = EscapeEnv(v)
	case "cookie":
		c := name + "=" + EscapeEnv(flat(",", ","))
		if prev := st.Headers["Cookie"]; prev != "" {
			c = prev + "; " + c
		}
		st.Headers["Cookie"] = c
	}
}

// delimiter is the separator a non-exploded query array or object uses in
// its style, as written in the URL: form ",", spaceDelimited "%20",
// pipeDelimited "|".
func delimiter(style string) string {
	switch style {
	case "spaceDelimited":
		return "%20"
	case "pipeDelimited":
		return "|"
	}
	return ","
}

// joinEscaped escapes each value with esc and joins them with sep.
func joinEscaped(vals []string, sep string, esc func(string) string) string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = esc(v)
	}
	return strings.Join(out, sep)
}
