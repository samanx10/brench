package importer

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// gen invents example values from JSON schemas, for parameters and bodies
// the spec gives no example for. The same seed gives the same values.
type gen struct {
	s     *spec
	rng   *rand.Rand
	stack map[*omap]bool
	count int      // values generated (for the note)
	notes []string // values that could not meet the schema, said once each

	skipExample bool // the next value call ignores example and default
	nodes       int  // schema nodes visited for the current top-level value
}

func (g *gen) note(n string) {
	for _, have := range g.notes {
		if have == n {
			return
		}
	}
	g.notes = append(g.notes, n)
}

func newGen(s *spec, seed uint64) *gen {
	return &gen{s: s, rng: rand.New(rand.NewPCG(seed, 0x6272656e6368)), stack: map[*omap]bool{}}
}

const maxGenDepth = 6

// Budgets for one generated value (a body or a parameter): a small spec
// whose schemas fan out (each level has W properties of the next) made
// W^6 values and hung the import. Past softGenNodes only required
// properties are filled; past maxGenNodes nothing more is.
const (
	softGenNodes = 2000
	maxGenNodes  = 20000
)

// value returns an example for schema, or false when it cannot make one
// (no schema, a cycle, too deep).
func (g *gen) value(schema any, depth int) (any, bool) {
	v, ok := g.value0(schema, depth)
	if o, isObj := v.(*omap); ok && isObj {
		g.discriminate(schema, o)
	}
	return v, ok
}

// discriminate sets the discriminator property of an object made for
// schema to the value that names its type: for a oneOf/anyOf with a
// discriminator, the alternative that was made; for a schema that inherits
// one (allOf with a parent that has it) or has its own, the schema itself.
// The value is the mapping key that points at the schema, else the
// schema's name, as the OpenAPI specification says. A property whose own
// schema fixes it (const, enum) is left alone.
func (g *gen) discriminate(schema any, o *omap) {
	sc := g.s.obj(schema)
	if sc == nil {
		return
	}
	for _, f := range []string{"oneOf", "anyOf"} {
		alts, ok := g.s.deref(sc.get(f)).([]any)
		d := g.s.obj(sc.get("discriminator"))
		if !ok || d == nil {
			continue
		}
		// The alternative the value was made from is the first that makes
		// one, as value0 picks it; match it by its properties.
		for _, a := range alts {
			if g.madeFrom(a, o) {
				g.setDiscriminator(d, refOf(a), a, o)
				return
			}
		}
		return
	}
	ref := refOf(schema)
	if ref == "" {
		return
	}
	if d := g.s.obj(sc.get("discriminator")); d != nil && sc.get("oneOf") == nil && sc.get("anyOf") == nil {
		g.setDiscriminator(d, ref, schema, o)
		return
	}
	if parts, ok := g.s.deref(sc.get("allOf")).([]any); ok {
		for _, part := range parts {
			if ps := g.s.obj(part); ps != nil {
				if d := g.s.obj(ps.get("discriminator")); d != nil {
					g.setDiscriminator(d, ref, schema, o)
					return
				}
			}
		}
	}
}

// madeFrom reports whether o could have been made from schema a: every
// property o has is one a declares (directly or through allOf).
func (g *gen) madeFrom(a any, o *omap) bool {
	props := map[string]bool{}
	g.collectProps(a, props, 0)
	for _, k := range o.keys {
		if !props[k] {
			return false
		}
	}
	return true
}

func (g *gen) collectProps(schema any, into map[string]bool, depth int) {
	sc := g.s.obj(schema)
	if sc == nil || depth > maxGenDepth {
		return
	}
	if ps := g.s.obj(sc.get("properties")); ps != nil {
		for _, k := range ps.keys {
			into[k] = true
		}
	}
	if parts, ok := g.s.deref(sc.get("allOf")).([]any); ok {
		for _, p := range parts {
			g.collectProps(p, into, depth+1)
		}
	}
}

// propSchema finds the schema of property name in schema or its allOf.
func (g *gen) propSchema(schema any, name string, depth int) *omap {
	sc := g.s.obj(schema)
	if sc == nil || depth > maxGenDepth {
		return nil
	}
	if ps := g.s.obj(sc.get("properties")); ps != nil {
		if p := g.s.obj(ps.get(name)); p != nil {
			return p
		}
	}
	if parts, ok := g.s.deref(sc.get("allOf")).([]any); ok {
		for _, p := range parts {
			if found := g.propSchema(p, name, depth+1); found != nil {
				return found
			}
		}
	}
	return nil
}

func (g *gen) setDiscriminator(d *omap, ref string, schema any, o *omap) {
	prop, _ := d.get("propertyName").(string)
	if prop == "" || ref == "" {
		return
	}
	if p := g.propSchema(schema, prop, 0); p != nil && (p.get("const") != nil || p.get("enum") != nil) {
		return
	}
	val := ref[strings.LastIndexByte(ref, '/')+1:]
	if m := g.s.obj(d.get("mapping")); m != nil {
		for _, k := range m.keys {
			if target, _ := m.get(k).(string); target == ref || target == val {
				val = k
				break
			}
		}
	}
	if _, has := o.m[prop]; !has {
		o.keys = append(o.keys, prop)
	}
	o.m[prop] = val
}

// refOf is the local $ref a schema is written as ("#/components/schemas/Cat"), or "".
func refOf(schema any) string {
	if o, ok := schema.(*omap); ok {
		if r, _ := o.get("$ref").(string); strings.HasPrefix(r, "#/") {
			return r
		}
	}
	return ""
}

func (g *gen) value0(schema any, depth int) (any, bool) {
	if depth == 0 {
		g.nodes = 0
	}
	g.nodes++
	if g.nodes > maxGenNodes {
		g.note(fmt.Sprintf("a schema expands to more than %d values: the example was cut short (give the spec an example to send instead)", maxGenNodes))
		return nil, false
	}
	sc := g.s.obj(schema)
	if sc == nil || depth > maxGenDepth || g.stack[sc] {
		return nil, false
	}
	g.stack[sc] = true
	defer delete(g.stack, sc)

	// skipExample: a uniqueItems array needs another item than the example.
	skip := g.skipExample
	g.skipExample = false
	for _, f := range []string{"const", "example", "default"} {
		if v, ok := sc.m[f]; ok && v != nil && (f == "const" || !skip) {
			return v, true
		}
	}
	if ex, ok := sc.get("examples").([]any); ok && len(ex) > 0 && !skip {
		return ex[0], true
	}
	if enum, ok := sc.get("enum").([]any); ok && len(enum) > 0 {
		g.count++
		return enum[g.rng.IntN(len(enum))], true
	}
	if all, ok := g.s.deref(sc.get("allOf")).([]any); ok && len(all) > 0 {
		merged := &omap{m: map[string]any{}}
		for _, part := range all {
			v, ok := g.value(part, depth+1)
			if !ok {
				continue
			}
			if o, isObj := v.(*omap); isObj {
				for _, k := range o.keys {
					if _, dup := merged.m[k]; !dup {
						merged.keys = append(merged.keys, k)
					}
					merged.m[k] = o.m[k]
				}
			} else if len(merged.keys) == 0 {
				return v, true
			}
		}
		if sc.get("properties") == nil {
			return merged, true
		}
		if v, ok := g.object(sc, depth); ok {
			for _, k := range v.keys {
				if _, dup := merged.m[k]; !dup {
					merged.keys = append(merged.keys, k)
				}
				merged.m[k] = v.m[k]
			}
		}
		return merged, true
	}
	for _, f := range []string{"oneOf", "anyOf"} {
		if alts, ok := g.s.deref(sc.get(f)).([]any); ok && len(alts) > 0 {
			for _, a := range alts {
				if v, ok := g.value(a, depth+1); ok {
					return v, true
				}
			}
			return nil, false
		}
	}

	typ := schemaType(sc)
	switch typ {
	case "object":
		return g.object(sc, depth)
	case "array":
		n := 1
		if v, ok := num(sc.get("minItems")); ok && v > 1 {
			n = int(math.Min(v, 5))
		}
		if v, ok := num(sc.get("maxItems")); ok && v >= 0 && int(v) < n {
			n = int(v)
		}
		unique, _ := sc.get("uniqueItems").(bool)
		out := make([]any, 0, n)
		seen := map[string]bool{}
		for tries := 0; len(out) < n && tries < n*10; tries++ {
			g.skipExample = unique && len(out) > 0
			v, ok := g.value(sc.get("items"), depth+1)
			g.skipExample = false
			if !ok {
				break
			}
			if unique {
				// Items are equal when their JSON is (object keys keep schema order).
				k, err := json.Marshal(v)
				if err != nil || seen[string(k)] {
					continue
				}
				seen[string(k)] = true
			}
			out = append(out, v)
		}
		if len(out) == 0 && sc.get("items") != nil && n > 0 {
			return nil, false
		}
		if unique && len(out) < n {
			g.note(fmt.Sprintf("an array with uniqueItems got %d distinct items, fewer than its minItems %d: the item schema allows too few values", len(out), n))
		}
		g.count++
		return out, true
	case "integer", "number":
		g.count++
		return g.number(sc, typ == "integer"), true
	case "boolean":
		g.count++
		return g.rng.IntN(2) == 0, true
	case "string":
		g.count++
		return g.str(sc), true
	case "null":
		return nil, false
	}
	return nil, false
}

// schemaType is the schema's type; 3.1 lists ("[string, null]") give the
// first non-null one; no type with properties is an object.
func schemaType(sc *omap) string {
	switch t := sc.get("type").(type) {
	case string:
		return t
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok && s != "null" {
				return s
			}
		}
	}
	if sc.get("properties") != nil {
		return "object"
	}
	if sc.get("items") != nil {
		return "array"
	}
	return ""
}

func (g *gen) object(sc *omap, depth int) (*omap, bool) {
	out := &omap{m: map[string]any{}}
	props := g.s.obj(sc.get("properties"))
	required := map[string]bool{}
	if req, ok := sc.get("required").([]any); ok {
		for _, r := range req {
			required[fmt.Sprint(r)] = true
		}
	}
	if props != nil {
		for _, k := range props.keys {
			if !required[k] && g.nodes > softGenNodes {
				g.note(fmt.Sprintf("a schema expands to more than %d values: optional properties past that were left out", softGenNodes))
				continue
			}
			p := g.s.obj(props.get(k))
			if p != nil {
				if ro, _ := p.get("readOnly").(bool); ro {
					// The server sets it; a request leaves it out, even
					// when required (that applies to responses only).
					continue
				}
			}
			v, ok := g.value(props.get(k), depth+1)
			if !ok {
				if required[k] {
					return nil, false
				}
				continue
			}
			out.keys = append(out.keys, k)
			out.m[k] = v
		}
	}
	return out, true
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

func (g *gen) number(sc *omap, integer bool) any {
	lo, hi := 1.0, 100.0
	hasLo, hasHi := false, false
	if v, ok := num(sc.get("minimum")); ok {
		lo, hasLo = v, true
	}
	if v, ok := num(sc.get("maximum")); ok {
		hi, hasHi = v, true
	}
	// 3.1: exclusiveMinimum is a number; 3.0: a boolean next to minimum.
	if v, ok := num(sc.get("exclusiveMinimum")); ok {
		lo, hasLo = v+0.01, true
		if integer {
			lo = math.Floor(v) + 1
		}
	} else if b, _ := sc.get("exclusiveMinimum").(bool); b && hasLo {
		lo += 0.01
		if integer {
			lo = math.Floor(lo-0.01) + 1
		}
	}
	if v, ok := num(sc.get("exclusiveMaximum")); ok {
		hi, hasHi = v-0.01, true
		if integer {
			hi = math.Ceil(v) - 1
		}
	} else if b, _ := sc.get("exclusiveMaximum").(bool); b && hasHi {
		hi -= 0.01
		if integer {
			hi = math.Ceil(hi+0.01) - 1
		}
	}
	switch {
	case hasLo && !hasHi:
		hi = lo + 99
	case hasHi && !hasLo:
		lo = math.Min(1, hi)
		if hi-lo > 99 {
			lo = hi - 99
		}
	}
	if hi < lo {
		hi = lo
	}
	if integer {
		a, b := int64(math.Ceil(lo)), int64(math.Floor(hi))
		if b < a {
			b = a
		}
		n := a + g.rng.Int64N(b-a+1)
		if m, ok := num(sc.get("multipleOf")); ok && m >= 1 {
			step := int64(m)
			n = (n / step) * step
			if n < a {
				n += step
			}
		}
		return n
	}
	f := lo + g.rng.Float64()*(hi-lo)
	f = math.Round(f*100) / 100
	return math.Min(math.Max(f, lo), hi)
}

var genEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func (g *gen) str(sc *omap) string {
	format, _ := sc.get("format").(string)
	if _, media := sc.m["contentMediaType"]; media && format == "" {
		format = "binary"
	}
	var s string
	switch strings.ToLower(format) {
	case "uuid":
		b := make([]byte, 16)
		for i := range b {
			b[i] = byte(g.rng.IntN(256))
		}
		b[6] = b[6]&0x0f | 0x40
		b[8] = b[8]&0x3f | 0x80
		s = fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
	case "date-time":
		s = genEpoch.Add(time.Duration(g.rng.IntN(365*24*3600)) * time.Second).Format(time.RFC3339)
	case "date":
		s = genEpoch.AddDate(0, 0, g.rng.IntN(365)).Format(time.DateOnly)
	case "time":
		s = genEpoch.Add(time.Duration(g.rng.IntN(24*3600)) * time.Second).Format(time.TimeOnly)
	case "email":
		s = fmt.Sprintf("user%d@example.com", g.rng.IntN(1000))
	case "uri", "url", "iri", "uri-reference":
		s = fmt.Sprintf("https://example.com/item/%d", g.rng.IntN(1000))
	case "hostname", "idn-hostname":
		s = "example.com"
	case "ipv4":
		s = fmt.Sprintf("192.0.2.%d", 1+g.rng.IntN(254)) // TEST-NET-1
	case "ipv6":
		s = fmt.Sprintf("2001:db8::%x", 1+g.rng.IntN(0xfffe))
	case "byte":
		s = base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("brench-%d", g.rng.IntN(1000))))
	case "binary":
		s = "brench test file\n"
	case "int32", "int64":
		s = strconv.Itoa(g.rng.IntN(1000))
	default:
		words := []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel"}
		s = words[g.rng.IntN(len(words))]
	}
	minLen, maxLen := 0, -1
	if v, ok := num(sc.get("minLength")); ok && v > 0 {
		minLen = int(v)
	}
	if v, ok := num(sc.get("maxLength")); ok && v >= 0 {
		maxLen = int(v)
	}
	if len(s) < minLen {
		s += strings.Repeat("x", minLen-len(s))
	}
	if maxLen >= 0 && len(s) > maxLen {
		s = s[:maxLen]
	}
	if pattern, ok := sc.get("pattern").(string); ok && pattern != "" {
		if re, err := regexp.Compile(pattern); err != nil || !re.MatchString(s) {
			if p, ok := fromPattern(g.rng, pattern, minLen, maxLen); ok {
				return p
			}
			g.note(fmt.Sprintf("no value matching pattern %q could be generated (brench reads common regexes: classes, groups, alternation, repeats; not lookarounds or backreferences); %q was sent instead: add an example to the spec (or --param for a parameter)", pattern, s))
		}
	}
	return s
}

// formEncode writes an object as application/x-www-form-urlencoded, in
// property order: arrays repeat the key, objects become JSON.
func formEncode(v any) (string, bool) {
	o, ok := v.(*omap)
	if !ok {
		return "", false
	}
	var parts []string
	for _, k := range o.keys {
		for _, val := range formValues(o.m[k]) {
			parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(val))
		}
	}
	return strings.Join(parts, "&"), true
}

func formValues(v any) []string {
	switch x := v.(type) {
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, formValues(e)...)
		}
		return out
	case *omap:
		b, _ := json.Marshal(x)
		return []string{string(b)}
	case nil:
		return []string{""}
	}
	s, _ := scalarString(v)
	return []string{s}
}

// multipartEncode writes an object as multipart/form-data. Properties with
// format binary (or base64) become file parts; encoding.<name>.contentType
// sets a part's type.
func (s *spec) multipartEncode(v any, schema, encoding *omap) (body, contentType string, ok bool) {
	o, isObj := v.(*omap)
	if !isObj {
		return "", "", false
	}
	props := s.obj(schema.get("properties"))
	var parts []formPart
	for _, k := range o.keys {
		ps := s.obj(props.get(k))
		isFile := false
		if ps != nil {
			f, _ := ps.get("format").(string)
			item := s.obj(ps.get("items"))
			if fi, _ := item.get("format").(string); fi == "binary" || fi == "base64" {
				f = fi
			}
			_, hasMedia := ps.m["contentMediaType"]
			isFile = f == "binary" || f == "base64" || hasMedia
		}
		ctype := ""
		if enc := s.obj(encoding.get(k)); enc != nil {
			ctype, _ = enc.get("contentType").(string)
			ctype, _, _ = strings.Cut(ctype, ",")
		}
		vals := []any{o.m[k]}
		if arr, isArr := o.m[k].([]any); isArr {
			vals = arr
		}
		for _, val := range vals {
			p := formPart{name: k}
			switch x := val.(type) {
			case *omap:
				b, _ := json.Marshal(x)
				p.value = string(b)
				if ctype == "" {
					p.ctype = "application/json"
				}
			default:
				p.value = formValues(x)[0]
			}
			if ctype != "" {
				p.ctype = ctype
			}
			if isFile {
				p.isFile, p.filename = true, k+".bin"
				if p.ctype == "" {
					p.ctype = "application/octet-stream"
				}
			}
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return "", "", false
	}
	b, boundary := multipartBody(parts)
	return b, "multipart/form-data; boundary=" + boundary, true
}
