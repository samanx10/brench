package importer

import (
	"encoding/json"
	"encoding/xml"
	"strings"
)

// isXML reports whether a media type is an XML one (application/xml,
// text/xml, application/atom+xml, ...).
func isXML(ct string) bool {
	base := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	return base == "application/xml" || base == "text/xml" || strings.HasSuffix(base, "+xml")
}

// xmlInfo is a schema's xml object (OpenAPI 3 and Swagger 2.0).
type xmlInfo struct {
	name, prefix, namespace string
	attribute, wrapped      bool
}

func (s *spec) xmlOf(schema *omap) xmlInfo {
	x := s.obj(schema.get("xml"))
	var xi xmlInfo
	if x == nil {
		return xi
	}
	xi.name, _ = x.get("name").(string)
	xi.prefix, _ = x.get("prefix").(string)
	xi.namespace, _ = x.get("namespace").(string)
	xi.attribute, _ = x.get("attribute").(bool)
	xi.wrapped, _ = x.get("wrapped").(bool)
	return xi
}

// refName is the last segment of a $ref (#/components/schemas/Pet -> Pet).
func refName(v any) string {
	o, ok := v.(*omap)
	if !ok {
		return ""
	}
	ref, _ := o.get("$ref").(string)
	if i := strings.LastIndexByte(ref, '/'); i >= 0 {
		return ref[i+1:]
	}
	return ""
}

// xmlEncode writes v as an XML document shaped by its schema: the root
// element is named by the schema's xml.name, else the name of the component
// it refers to, else "root"; properties become child elements (or attributes
// with xml.attribute), arrays repeat their items (inside a wrapper element
// with xml.wrapped), and xml.prefix and xml.namespace are honoured.
func (s *spec) xmlEncode(v any, rawSchema any) string {
	schema := s.obj(rawSchema)
	name := s.xmlOf(schema).name
	if name == "" {
		name = refName(rawSchema)
	}
	if name == "" {
		name = "root"
	}
	var b strings.Builder
	b.WriteString(xml.Header)
	s.xmlElement(&b, name, v, schema, true, 0)
	b.WriteByte('\n')
	return b.String()
}

func qname(xi xmlInfo, name string) string {
	if xi.name != "" {
		name = xi.name
	}
	if xi.prefix != "" {
		return xi.prefix + ":" + name
	}
	return name
}

func nsAttr(xi xmlInfo) string {
	if xi.namespace == "" {
		return ""
	}
	attr := "xmlns"
	if xi.prefix != "" {
		attr += ":" + xi.prefix
	}
	return " " + attr + `="` + xmlEscape(xi.namespace) + `"`
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// xmlScalar is the text of a scalar value; objects and arrays nested where
// no schema says how to write them become JSON text.
func xmlScalar(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := scalarString(v); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *spec) xmlElement(b *strings.Builder, name string, v any, schema *omap, root bool, depth int) {
	xi := s.xmlOf(schema)
	tag := qname(xi, name)
	if root {
		tag = name
		if xi.prefix != "" {
			tag = xi.prefix + ":" + name
		}
	}
	if depth > maxGenDepth+2 {
		return
	}
	switch x := v.(type) {
	case *omap:
		props := s.obj(schema.get("properties"))
		b.WriteString("<" + tag + nsAttr(xi))
		var children []string
		for _, k := range x.keys {
			ps := s.obj(props.get(k))
			if pi := s.xmlOf(ps); pi.attribute {
				if _, isScalar := scalarString(x.m[k]); isScalar {
					b.WriteString(" " + qname(pi, k) + `="` + xmlEscape(xmlScalar(x.m[k])) + `"`)
					continue
				}
			}
			children = append(children, k)
		}
		if len(children) == 0 {
			b.WriteString("/>")
			return
		}
		b.WriteByte('>')
		for _, k := range children {
			s.xmlProperty(b, k, x.m[k], s.obj(props.get(k)), depth+1)
		}
		b.WriteString("</" + tag + ">")
	case []any:
		// A top-level array: a wrapper named like the schema, one element per item.
		b.WriteString("<" + tag + nsAttr(xi) + ">")
		items := s.obj(schema.get("items"))
		itemName := refName(schema.get("items"))
		if itemName == "" {
			itemName = "item"
		}
		for _, e := range x {
			s.xmlElement(b, itemName, e, items, false, depth+1)
		}
		b.WriteString("</" + tag + ">")
	default:
		b.WriteString("<" + tag + nsAttr(xi) + ">" + xmlEscape(xmlScalar(x)) + "</" + tag + ">")
	}
}

// xmlProperty writes one property: arrays repeat the item element, named by
// the items' xml.name or else the property name, inside a wrapper with
// xml.wrapped.
func (s *spec) xmlProperty(b *strings.Builder, name string, v any, ps *omap, depth int) {
	arr, isArr := v.([]any)
	if !isArr {
		s.xmlElement(b, name, v, ps, false, depth)
		return
	}
	xi := s.xmlOf(ps)
	items := s.obj(ps.get("items"))
	itemName := name
	if n := s.xmlOf(items).name; n != "" {
		itemName = n
	}
	if xi.wrapped {
		tag := qname(xi, name)
		b.WriteString("<" + tag + nsAttr(xi) + ">")
		defer b.WriteString("</" + tag + ">")
	}
	for _, e := range arr {
		s.xmlElement(b, itemName, e, items, false, depth+1)
	}
}
