package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"

	"gopkg.in/yaml.v3"
)

// OpenAPIOptions controls an OpenAPI import.
type OpenAPIOptions struct {
	Methods  []string          // operations to keep, upper case (default GET)
	BaseURL  string            // overrides servers[0]
	Params   map[string]string // name -> value, beats any example in the spec
	MaxSteps int               // 0 = MaxSteps

	// Path is the spec's file (or URL); relative external $refs resolve
	// against it, and so does a relative server URL when it is a URL.
	// ReadFile reads them (default os.ReadFile).
	Path     string
	ReadFile func(string) ([]byte, error)
	// AllowRemoteRefs lets $refs to http(s) URLs be fetched with Fetch
	// (which must apply the private-address rules). Off by default.
	AllowRemoteRefs bool
	Fetch           func(url string) ([]byte, error)

	// NoGenerate turns off example generation from schemas: parameters and
	// bodies without an example are then skipped, as before.
	NoGenerate bool
	// Seed makes generated values reproducible (same seed, same config).
	Seed uint64
	// OnNote receives notes (how many values were generated). Optional.
	OnNote func(string)
}

// omap is a YAML/JSON object that remembers its key order, so steps come
// out in the order the spec lists them.
type omap struct {
	keys []string
	m    map[string]any
}

func (o *omap) get(k string) any {
	if o == nil {
		return nil
	}
	return o.m[k]
}

func (o *omap) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		vb, err := json.Marshal(o.m[k])
		if err != nil {
			return nil, err
		}
		b.Write(vb)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func toValue(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return toValue(n.Content[0])
	case yaml.AliasNode:
		return toValue(n.Alias)
	case yaml.MappingNode:
		o := &omap{m: map[string]any{}}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			v, err := toValue(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			if _, dup := o.m[k]; !dup {
				o.keys = append(o.keys, k)
			}
			o.m[k] = v
		}
		return o, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := toValue(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	default:
		var v any
		if err := n.Decode(&v); err != nil {
			return nil, err
		}
		return v, nil
	}
}

type spec struct {
	root *omap
	gen  *gen // nil: never invent values
}

// pointerUnescape undoes JSON pointer escapes (built once: deref runs per
// path segment of every schema visit).
var pointerUnescape = strings.NewReplacer("~1", "/", "~0", "~")

// deref follows local $ref pointers (#/components/...), at most 32 deep.
func (s *spec) deref(v any) any {
	for range 32 {
		o, ok := v.(*omap)
		if !ok {
			return v
		}
		ref, ok := o.get("$ref").(string)
		if !ok {
			return v
		}
		if !strings.HasPrefix(ref, "#/") {
			return nil // external references are not followed
		}
		var cur any = s.root
		for _, part := range strings.Split(ref[2:], "/") {
			if p, err := url.PathUnescape(part); err == nil { // RFC 6901: decode %XX first
				part = p
			}
			part = pointerUnescape.Replace(part)
			co, ok := cur.(*omap)
			if !ok {
				return nil
			}
			cur = co.get(part)
		}
		v = cur
	}
	return nil
}

func (s *spec) obj(v any) *omap {
	o, _ := s.deref(v).(*omap)
	return o
}

var httpMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

// ImportOpenAPI turns an OpenAPI 3.0 or 3.1 document (YAML or JSON) into a
// weighted scenario with one step per operation it can fill in. env lists the
// ${env:NAME} variables used for the spec's security schemes.
func ImportOpenAPI(data []byte, o OpenAPIOptions) (cfg models.TestConfig, env []string, skipped []Skipped, err error) {
	v, err := parseDoc(data)
	if err != nil {
		return cfg, nil, nil, err
	}
	root, ok := v.(*omap)
	if !ok {
		return cfg, nil, nil, fmt.Errorf("not an OpenAPI document: the top level is not an object")
	}
	s := &spec{root: root}
	swagger := false
	if sw, ok := root.get("swagger").(string); ok {
		if !strings.HasPrefix(sw, "2.") {
			return cfg, nil, nil, fmt.Errorf("this is a Swagger %s document: brench reads Swagger 2.0 and OpenAPI 3.0/3.1", sw)
		}
		swagger = true
	} else if ver := fmt.Sprint(root.get("openapi")); !strings.HasPrefix(ver, "3.") {
		return cfg, nil, nil, fmt.Errorf("not an OpenAPI document (no \"openapi: 3.x\" or \"swagger: \"2.0\"\" field)")
	}
	if o.ReadFile == nil {
		o.ReadFile = os.ReadFile
	}
	if err := inlineRefs(root, o); err != nil {
		return cfg, nil, nil, err
	}
	if swagger {
		s.convertSwagger(o.Path)
	}
	if !o.NoGenerate {
		s.gen = newGen(s, o.Seed)
	}
	if o.MaxSteps <= 0 {
		o.MaxSteps = MaxSteps
	}
	methods := map[string]bool{}
	for _, m := range o.Methods {
		methods[strings.ToLower(strings.TrimSpace(m))] = true
	}
	if len(methods) == 0 {
		methods["get"] = true
	}

	base, err := s.baseURL(o.BaseURL, o.Path)
	if err != nil {
		return cfg, nil, nil, err
	}
	// a login in the server URL (or --base-url) is a credential, as in the
	// other imports: the config gets ${env:URL_PASSWORD} (or URL_USERINFO)
	login := &redactor{byValue: map[string]string{}, used: map[string]bool{}}
	base = login.userinfo(base)

	auth := newAuth(s)
	paths := s.obj(root.get("paths"))
	if paths == nil || len(paths.keys) == 0 {
		return cfg, nil, nil, fmt.Errorf("the spec has no paths")
	}
	var steps []models.Step
	names := map[string]int{}
	for _, p := range paths.keys {
		item := s.obj(paths.get(p))
		if item == nil {
			continue
		}
		for _, m := range httpMethods {
			op := s.obj(item.get(m))
			if op == nil || !methods[m] {
				continue
			}
			what := strings.ToUpper(m) + " " + p
			st, why := s.step(base, p, strings.ToUpper(m), item, op, o.Params, auth)
			if why != "" {
				skipped = append(skipped, Skipped{what, why})
				continue
			}
			name := what
			if id, ok := op.get("operationId").(string); ok && id != "" {
				name = id
			}
			st.Name = uniqueName(names, name)
			st.Weight = 1
			steps = append(steps, st)
		}
	}
	if len(steps) == 0 {
		if len(skipped) > 0 {
			return cfg, nil, skipped, fmt.Errorf("no operation could be filled in (%d skipped; first: %s: %s)", len(skipped), skipped[0].What, skipped[0].Why)
		}
		list := "GET"
		if len(o.Methods) > 0 {
			list = strings.ToUpper(strings.Join(o.Methods, ","))
		}
		return cfg, nil, nil, fmt.Errorf("the spec has no %s operations (choose others with --methods)", list)
	}
	if len(steps) > o.MaxSteps {
		for _, st := range steps[o.MaxSteps:] {
			skipped = append(skipped, Skipped{st.Method + " " + st.URL, fmt.Sprintf("over the %d-step scenario limit (narrow it with --methods or import part of the spec)", o.MaxSteps)})
		}
		steps = steps[:o.MaxSteps]
	}
	if info := s.obj(root.get("info")); info != nil {
		if t, ok := info.get("title").(string); ok {
			cfg.Name = t
		}
	}
	cfg.Scenario = &models.Scenario{Mode: models.ScenarioWeighted, Steps: steps}
	if s.gen != nil && s.gen.count > 0 && o.OnNote != nil {
		what := "values had no example and were"
		if s.gen.count == 1 {
			what = "value had no example and was"
		}
		o.OnNote(fmt.Sprintf("%d %s generated from the schema (seed %d; --seed N for others, --no-generate to skip such operations instead)", s.gen.count, what, o.Seed))
	}
	if s.gen != nil && o.OnNote != nil {
		for _, n := range s.gen.notes {
			o.OnNote(n)
		}
	}
	env = auth.names()
	for n := range login.used {
		env = append(env, n)
	}
	sort.Strings(env)
	return cfg, env, skipped, nil
}

var serverVar = regexp.MustCompile(`\{([^}]+)\}`)

// baseURL is the target: override, else servers[0] with its variables set
// to their defaults. A relative server URL (/v1, or a Swagger 2.0 spec
// without host) is resolved against the spec's own URL when it was fetched
// from one, as the specifications say.
func (s *spec) baseURL(override, docPath string) (string, error) {
	if override != "" {
		if !strings.Contains(override, "://") {
			return "", fmt.Errorf("--base-url %q needs a scheme, for example https://%s", override, override)
		}
		return strings.TrimRight(override, "/"), nil
	}
	servers, _ := s.deref(s.root.get("servers")).([]any)
	if len(servers) == 0 {
		return "", fmt.Errorf("the spec lists no servers: pass --base-url https://your-host")
	}
	srv := s.obj(servers[0])
	raw, _ := srv.get("url").(string)
	vars := s.obj(srv.get("variables"))
	raw = serverVar.ReplaceAllStringFunc(raw, func(m string) string {
		name := m[1 : len(m)-1]
		if v := s.obj(vars.get(name)); v != nil {
			if d, ok := v.m["default"]; ok {
				return fmt.Sprint(d)
			}
		}
		return m
	})
	if !strings.Contains(raw, "://") && isRemote(docPath) {
		if d, err := url.Parse(docPath); err == nil {
			if r, err := url.Parse(raw); err == nil {
				raw = d.ResolveReference(r).String()
			}
		}
	}
	if !strings.Contains(raw, "://") {
		return "", fmt.Errorf("servers[0] is %q, not a full URL: pass --base-url https://your-host%s", raw, raw)
	}
	return strings.TrimRight(raw, "/"), nil
}

// step builds one operation, or says why it cannot.
func (s *spec) step(base, p, method string, item, op *omap, overrides map[string]string, auth *authSet) (models.Step, string) {
	st := models.Step{Method: method, Headers: map[string]string{}}
	// Path-level parameters, overridden by operation ones with the same name and place.
	type key struct{ name, in string }
	params := map[key]*omap{}
	var order []key
	for _, src := range []any{item.get("parameters"), op.get("parameters")} {
		list, _ := s.deref(src).([]any)
		for _, raw := range list {
			pm := s.obj(raw)
			if pm == nil {
				continue
			}
			k := key{fmt.Sprint(pm.get("name")), fmt.Sprint(pm.get("in"))}
			if _, ok := params[k]; !ok {
				order = append(order, k)
			}
			params[k] = pm
		}
	}
	u := p
	var query []string
	for _, k := range order {
		pm := params[k]
		required, _ := pm.get("required").(bool)
		if pairs, isObj := s.objectParam(pm, overrides); isObj {
			// An object value is written in the parameter's style
			// (deepObject, form, simple), not as JSON.
			if !required && k.in != "path" {
				if _, given := overrides[k.name]; !given {
					continue
				}
			}
			s.writeObjectParam(k.name, k.in, pm, pairs, &u, &query, &st)
			continue
		}
		vals, ok := s.paramValues(pm, overrides)
		if !ok {
			if k.in == "path" {
				return st, fmt.Sprintf("path parameter {%s} has no example or default: pass --param %s=VALUE", k.name, k.name)
			}
			if required {
				return st, fmt.Sprintf("required %s parameter %q has no example or default: pass --param %s=VALUE", k.in, k.name, k.name)
			}
			continue
		}
		if !required && k.in != "path" {
			if _, given := overrides[k.name]; !given {
				continue // optional parameters stay out unless asked for
			}
		}
		switch k.in {
		case "path":
			u = strings.ReplaceAll(u, "{"+k.name+"}", joinEscaped(vals, ",", url.PathEscape))
		case "query":
			qe := func(s string) string { return url.QueryEscape(EscapeEnv(s)) }
			if explode, set := pm.get("explode").(bool); set && !explode && len(vals) > 1 {
				// One parameter, the values joined by the style's
				// delimiter, which is not escaped: tags=small,friendly.
				style, _ := pm.get("style").(string)
				query = append(query, url.QueryEscape(k.name)+"="+joinEscaped(vals, delimiter(style), qe))
				break
			}
			for _, v := range vals {
				query = append(query, url.QueryEscape(k.name)+"="+qe(v))
			}
		case "header":
			st.Headers[k.name] = EscapeEnv(strings.Join(vals, ","))
		case "cookie":
			c := k.name + "=" + EscapeEnv(strings.Join(vals, ","))
			if prev := st.Headers["Cookie"]; prev != "" {
				c = prev + "; " + c
			}
			st.Headers["Cookie"] = c
		}
	}
	if m := serverVar.FindString(u); m != "" {
		return st, fmt.Sprintf("path parameter %s is not declared in the spec: pass --param %s=VALUE", m, m[1:len(m)-1])
	}
	if accept, ok := op.get("x-brench-accept").(string); ok {
		if _, set := st.Headers["Accept"]; !set {
			st.Headers["Accept"] = accept
		}
	}
	auth.apply(op, &st, &query)
	st.URL = base + u
	if len(query) > 0 {
		st.URL += "?" + strings.Join(query, "&")
	}

	if rb := s.obj(op.get("requestBody")); rb != nil {
		required, _ := rb.get("required").(bool)
		body, ct, ok := s.bodyExample(rb)
		switch {
		case ok:
			st.Body = EscapeEnv(body)
			st.Headers["Content-Type"] = ct
		case required:
			if s.gen == nil {
				return st, "the request body has no example: add one to the spec (requestBody content example)"
			}
			return st, "the request body has no example and none could be generated from its schema: add one to the spec (requestBody content example)"
		}
	}
	if len(st.Headers) == 0 {
		st.Headers = nil
	}
	return st, ""
}

// paramValues finds a value for a parameter: --param, then example,
// examples, schema example, default, enum. Arrays give several values.
func (s *spec) paramValues(pm *omap, overrides map[string]string) ([]string, bool) {
	name := fmt.Sprint(pm.get("name"))
	if v, ok := overrides[name]; ok {
		return []string{v}, true
	}
	if v, ok := s.example(pm); ok {
		return scalarValues(v)
	}
	if content := s.obj(pm.get("content")); content != nil && len(content.keys) > 0 {
		if v, ok := s.example(s.obj(content.get(content.keys[0]))); ok {
			if b, err := json.Marshal(v); err == nil {
				return []string{string(b)}, true
			}
		}
	}
	schema := s.obj(pm.get("schema"))
	if schema != nil {
		for _, f := range []string{"example", "default"} {
			if v, ok := schema.m[f]; ok {
				return scalarValues(v)
			}
		}
		if ex, ok := schema.get("examples").([]any); ok && len(ex) > 0 {
			return scalarValues(ex[0])
		}
		if enum, ok := schema.get("enum").([]any); ok && len(enum) > 0 {
			return scalarValues(enum[0])
		}
		if s.gen != nil {
			if v, ok := s.gen.value(schema, 0); ok {
				if o, isObj := v.(*omap); isObj {
					b, err := json.Marshal(o)
					return []string{string(b)}, err == nil
				}
				return scalarValues(v)
			}
		}
	}
	return nil, false
}

// example returns the example of a parameter or media type object:
// example, else the first of examples (each an Example object with value).
func (s *spec) example(o *omap) (any, bool) {
	if o == nil {
		return nil, false
	}
	if v, ok := o.m["example"]; ok {
		return v, true
	}
	if exs := s.obj(o.get("examples")); exs != nil {
		for _, k := range exs.keys {
			if ex := s.obj(exs.get(k)); ex != nil {
				if v, ok := ex.m["value"]; ok {
					return s.deref(v), true
				}
			}
		}
	}
	return nil, false
}

func scalarValues(v any) ([]string, bool) {
	switch x := v.(type) {
	case nil:
		return nil, false
	case []any:
		var out []string
		for _, e := range x {
			s, ok := scalarString(e)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, len(out) > 0
	}
	s, ok := scalarString(v)
	if !ok {
		return nil, false
	}
	return []string{s}, true
}

func scalarString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case int:
		return strconv.Itoa(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case uint64:
		return strconv.FormatUint(x, 10), true
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10), true
		}
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return "", false
}

// bodyExample picks a media type (JSON first, then form encodings, XML,
// text, the rest) and returns its example, or one generated from its schema.
func (s *spec) bodyExample(rb *omap) (body, contentType string, ok bool) {
	content := s.obj(rb.get("content"))
	if content == nil {
		return "", "", false
	}
	rank := func(ct string) int {
		switch base := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0])); {
		case base == "application/json":
			return 0
		case strings.HasSuffix(base, "+json") || strings.HasSuffix(base, "/json"):
			return 1
		case base == "application/x-www-form-urlencoded":
			return 2
		case base == "multipart/form-data":
			return 3
		case isXML(base):
			return 4
		case strings.HasPrefix(base, "text/"):
			return 5
		}
		return 6
	}
	order := append([]string(nil), content.keys...)
	sort.SliceStable(order, func(i, j int) bool { return rank(order[i]) < rank(order[j]) })
	for _, ct := range order {
		mt := s.obj(content.get(ct))
		schema := s.obj(mt.get("schema"))
		v, found := s.example(mt)
		if !found && schema != nil {
			v, found = schema.m["example"]
			if !found {
				if ex, ok := schema.get("examples").([]any); ok && len(ex) > 0 {
					v, found = ex[0], true
				}
			}
		}
		if !found && s.gen != nil && schema != nil {
			v, found = s.gen.value(schema, 0)
		}
		if !found {
			continue
		}
		switch rank(ct) {
		case 0, 1:
			b, err := json.Marshal(v)
			if err != nil {
				continue
			}
			return string(b), ct, true
		case 2:
			if str, isStr := v.(string); isStr {
				return str, ct, true
			}
			if b, ok := formEncode(v); ok {
				return b, ct, true
			}
		case 3:
			if b, mct, ok := s.multipartEncode(v, schema, s.obj(mt.get("encoding"))); ok {
				return b, mct, true
			}
		case 4:
			if str, isStr := v.(string); isStr {
				return str, ct, true // an example written as XML
			}
			return s.xmlEncode(v, mt.get("schema")), ct, true
		default:
			if str, isStr := v.(string); isStr {
				return str, ct, true
			}
			if rank(ct) == 5 {
				if str, ok := scalarString(v); ok {
					return str, ct, true
				}
			}
		}
	}
	return "", "", false
}

// authSet turns the spec's security schemes into ${env:NAME} placeholders.
type authSet struct {
	s       *spec
	schemes *omap
	global  any
	used    map[string]bool
}

func newAuth(s *spec) *authSet {
	a := &authSet{s: s, global: s.root.get("security"), used: map[string]bool{}}
	if comps := s.obj(s.root.get("components")); comps != nil {
		a.schemes = s.obj(comps.get("securitySchemes"))
	}
	return a
}

func (a *authSet) apply(op *omap, st *models.Step, query *[]string) {
	sec := a.global
	if v, ok := op.m["security"]; ok {
		sec = v
	}
	reqs, _ := a.s.deref(sec).([]any)
	if len(reqs) == 0 || a.schemes == nil {
		return
	}
	// The first alternative is enough; an empty one ({}) means no auth.
	req := a.s.obj(reqs[0])
	if req == nil {
		return
	}
	for _, name := range req.keys {
		sc := a.s.obj(a.schemes.get(name))
		if sc == nil {
			continue
		}
		typ := strings.ToLower(fmt.Sprint(sc.get("type")))
		switch typ {
		case "http":
			switch strings.ToLower(fmt.Sprint(sc.get("scheme"))) {
			case "basic":
				st.Headers["Authorization"] = "Basic " + a.ph("BASIC_AUTH")
			default:
				st.Headers["Authorization"] = "Bearer " + a.ph("TOKEN")
			}
		case "oauth2", "openidconnect":
			st.Headers["Authorization"] = "Bearer " + a.ph("TOKEN")
		case "apikey":
			pname := fmt.Sprint(sc.get("name"))
			ph := a.ph(envName(pname))
			switch strings.ToLower(fmt.Sprint(sc.get("in"))) {
			case "header":
				st.Headers[pname] = ph
			case "query":
				*query = append(*query, url.QueryEscape(pname)+"="+ph)
			case "cookie":
				c := pname + "=" + ph
				if prev := st.Headers["Cookie"]; prev != "" {
					c = prev + "; " + c
				}
				st.Headers["Cookie"] = c
			}
		}
	}
}

func (a *authSet) ph(name string) string {
	a.used[name] = true
	return "${env:" + name + "}"
}

func (a *authSet) names() []string {
	out := make([]string, 0, len(a.used))
	for n := range a.used {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// EscapeEnv makes text that reads ${env: literal in a brench config.
func EscapeEnv(s string) string { return strings.ReplaceAll(s, "${env:", "$${env:") }
