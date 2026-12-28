package importer

import (
	"fmt"
	"strings"
)

func newOmap() *omap { return &omap{m: map[string]any{}} }

func (o *omap) set(k string, v any) {
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
}

// convertSwagger rewrites a Swagger 2.0 document in place into the OpenAPI
// 3 shape the importer reads: servers from schemes/host/basePath,
// components from definitions/parameters/securityDefinitions, and per
// operation a requestBody from body or formData parameters (consumes picks
// the media type) and schema objects for the other parameters. produces
// becomes an Accept header (x-brench-accept). The original sections stay,
// so #/definitions/... refs keep working. Without schemes the scheme is the
// one the document was fetched with (docPath), as Swagger 2.0 says; https
// for a local file.
func (s *spec) convertSwagger(docPath string) {
	r := s.root
	if host, ok := r.get("host").(string); ok && host != "" {
		scheme := "https"
		if strings.HasPrefix(strings.ToLower(docPath), "http://") {
			scheme = "http"
		}
		if list, ok := r.get("schemes").([]any); ok && len(list) > 0 {
			scheme = fmt.Sprint(list[0])
			for _, x := range list {
				if fmt.Sprint(x) == "https" {
					scheme = "https"
				}
			}
		}
		base, _ := r.get("basePath").(string)
		srv := newOmap()
		srv.set("url", scheme+"://"+host+strings.TrimRight(base, "/"))
		r.set("servers", []any{srv})
	} else if base, ok := r.get("basePath").(string); ok && base != "" {
		srv := newOmap()
		srv.set("url", base)
		r.set("servers", []any{srv})
	}
	comps := newOmap()
	if d := r.get("definitions"); d != nil {
		comps.set("schemas", d)
	}
	if sd := s.obj(r.get("securityDefinitions")); sd != nil {
		schemes := newOmap()
		for _, k := range sd.keys {
			def := s.obj(sd.get(k))
			if def == nil {
				continue
			}
			out := newOmap()
			switch strings.ToLower(fmt.Sprint(def.get("type"))) {
			case "basic":
				out.set("type", "http")
				out.set("scheme", "basic")
			case "apikey":
				out.set("type", "apiKey")
				out.set("name", def.get("name"))
				out.set("in", def.get("in"))
			case "oauth2":
				out.set("type", "oauth2")
			default:
				continue
			}
			schemes.set(k, out)
		}
		comps.set("securitySchemes", schemes)
	}
	r.set("components", comps)

	consumes, _ := r.get("consumes").([]any)
	produces, _ := r.get("produces").([]any)
	paths := s.obj(r.get("paths"))
	if paths == nil {
		return
	}
	for _, p := range paths.keys {
		item := s.obj(paths.get(p))
		if item == nil {
			continue
		}
		if list, ok := s.deref(item.get("parameters")).([]any); ok {
			var bodyish []any
			for _, raw := range list {
				if pm := s.obj(raw); pm != nil {
					if in := fmt.Sprint(pm.get("in")); in == "body" || in == "formData" {
						bodyish = append(bodyish, pm)
					}
				}
			}
			item.set("parameters", s.swaggerParams(list, nil, nil))
			item.set("x-brench-body", bodyish)
		}
		for _, m := range httpMethods {
			op := s.obj(item.get(m))
			if op == nil {
				continue
			}
			c, p := consumes, produces
			if l, ok := op.get("consumes").([]any); ok {
				c = l
			}
			if l, ok := op.get("produces").([]any); ok {
				p = l
			}
			if len(p) > 0 {
				a := fmt.Sprint(p[0])
				for _, x := range p {
					if strings.Contains(fmt.Sprint(x), "json") {
						a = fmt.Sprint(x)
						break
					}
				}
				if a != "" && a != "*/*" {
					op.set("x-brench-accept", a)
				}
			}
			list, _ := s.deref(op.get("parameters")).([]any)
			// Path-level body/formData parameters apply to the operation too.
			if pl, ok := item.get("x-brench-body").([]any); ok && len(pl) > 0 {
				list = append(append([]any{}, pl...), list...)
			}
			op.set("parameters", s.swaggerParams(list, op, c))
		}
	}
}

// swaggerParams converts Swagger 2.0 parameters. body and formData ones
// become op's requestBody (when op is not nil).
func (s *spec) swaggerParams(list []any, op *omap, consumes []any) []any {
	var out []any
	var form []*omap
	for _, raw := range list {
		pm := s.obj(raw)
		if pm == nil {
			continue
		}
		in := fmt.Sprint(pm.get("in"))
		switch in {
		case "body":
			if op == nil {
				continue
			}
			ct := "application/json"
			for _, c := range consumes {
				if strings.Contains(fmt.Sprint(c), "json") {
					ct = fmt.Sprint(c)
					break
				}
			}
			if len(consumes) > 0 && !strings.Contains(ct, "json") {
				ct = fmt.Sprint(consumes[0])
			}
			mt := newOmap()
			mt.set("schema", pm.get("schema"))
			if ex, ok := pm.m["x-example"]; ok {
				mt.set("example", ex)
			}
			content := newOmap()
			content.set(ct, mt)
			rb := newOmap()
			rb.set("content", content)
			rb.set("required", pm.get("required"))
			op.set("requestBody", rb)
		case "formData":
			form = append(form, pm)
		default:
			if pm.get("schema") != nil {
				out = append(out, pm)
				continue
			}
			np := newOmap()
			sc := newOmap()
			for _, k := range pm.keys {
				switch k {
				case "name", "in", "required", "description":
					np.set(k, pm.m[k])
				case "x-example":
					np.set("example", pm.m[k])
				case "collectionFormat":
					switch cf := fmt.Sprint(pm.m[k]); cf {
					case "multi":
						np.set("explode", true) // x=a&x=b; not the csv default below
					case "ssv", "pipes":
						np.set("explode", false)
						np.set("style", map[string]string{"ssv": "spaceDelimited", "pipes": "pipeDelimited"}[cf])
					default:
						np.set("explode", false)
					}
				default:
					if !strings.HasPrefix(k, "x-") {
						sc.set(k, pm.m[k])
					}
				}
			}
			if in == "query" && sc.get("type") == "array" && np.get("explode") == nil {
				np.set("explode", false) // csv is the 2.0 default
			}
			np.set("schema", sc)
			out = append(out, np)
		}
	}
	if len(form) > 0 && op != nil {
		ct := "application/x-www-form-urlencoded"
		hasFile := false
		for _, f := range form {
			if fmt.Sprint(f.get("type")) == "file" {
				hasFile = true
			}
		}
		for _, c := range consumes {
			if strings.HasPrefix(fmt.Sprint(c), "multipart/") {
				ct = fmt.Sprint(c)
			}
		}
		if hasFile {
			ct = "multipart/form-data"
		}
		props := newOmap()
		var required []any
		for _, f := range form {
			sc := newOmap()
			for _, k := range f.keys {
				switch k {
				case "name", "in", "required", "description", "collectionFormat":
				case "x-example":
					sc.set("example", f.m[k])
				case "type":
					if fmt.Sprint(f.m[k]) == "file" {
						sc.set("type", "string")
						sc.set("format", "binary")
					} else {
						sc.set("type", f.m[k])
					}
				default:
					if !strings.HasPrefix(k, "x-") {
						sc.set(k, f.m[k])
					}
				}
			}
			name := fmt.Sprint(f.get("name"))
			props.set(name, sc)
			if req, _ := f.get("required").(bool); req {
				required = append(required, name)
			}
		}
		schema := newOmap()
		schema.set("type", "object")
		schema.set("properties", props)
		if len(required) > 0 {
			schema.set("required", required)
		}
		mt := newOmap()
		mt.set("schema", schema)
		content := newOmap()
		content.set(ct, mt)
		rb := newOmap()
		rb.set("content", content)
		rb.set("required", len(required) > 0)
		op.set("requestBody", rb)
	}
	return out
}
