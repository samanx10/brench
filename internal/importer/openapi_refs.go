package importer

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Limits for external $ref resolution.
const (
	maxRefDocs     = 50
	maxRefDocBytes = 4 << 20
)

// refLoader inlines external $refs (other files, or URLs with
// AllowRemoteRefs) into the spec tree. Local refs of the root document
// (#/components/...) stay as they are and are followed lazily by
// spec.deref; local refs inside other documents are inlined, because they
// point into that document. Recursive schemas become cycles in the tree
// (a pointer back to the node being resolved); the example generator
// stops at them.
type refLoader struct {
	root     string // location of the root document ("" = unknown)
	o        OpenAPIOptions
	docs     map[string]any
	resolved map[string]any
	active   map[string]bool
	walked   map[*omap]bool
}

func parseDoc(data []byte) (any, error) {
	var n yaml.Node
	if err := yaml.Unmarshal(data, &n); err != nil {
		return nil, fmt.Errorf("not valid YAML or JSON: %v", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	return toValue(&n)
}

func isRemote(loc string) bool {
	l := strings.ToLower(loc)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// join resolves ref (the part before #) against the document at base.
func (l *refLoader) join(base, ref string) (string, error) {
	if isRemote(ref) {
		return ref, nil
	}
	if strings.Contains(ref, "://") {
		return "", fmt.Errorf("$ref %q: only relative files and http(s) URLs are supported", ref)
	}
	if isRemote(base) {
		b, err := url.Parse(base)
		if err != nil {
			return "", err
		}
		r, err := url.Parse(ref)
		if err != nil {
			return "", fmt.Errorf("$ref %q: %v", ref, err)
		}
		// A document fetched over the network can only point at other
		// network documents: "C:/Users/x/secret.json" parses as scheme
		// "c" and must not become a local file read.
		res := b.ResolveReference(r).String()
		if !isRemote(res) {
			return "", fmt.Errorf("$ref %q in a remote document resolves to %q: a remote spec can only reference http(s) URLs, never local files", ref, res)
		}
		return res, nil
	}
	if base == "" {
		return "", fmt.Errorf("$ref %q points to another file, but the spec was not read from a file", ref)
	}
	p := filepath.FromSlash(ref)
	if u, err := url.PathUnescape(p); err == nil {
		p = u
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(filepath.Dir(base), p)
	}
	return filepath.Clean(p), nil
}

func (l *refLoader) load(loc string) (any, error) {
	if d, ok := l.docs[loc]; ok {
		return d, nil
	}
	if len(l.docs) >= maxRefDocs {
		return nil, fmt.Errorf("the spec references more than %d documents", maxRefDocs)
	}
	var (
		data []byte
		err  error
	)
	if isRemote(loc) {
		if !l.o.AllowRemoteRefs || l.o.Fetch == nil {
			return nil, fmt.Errorf("$ref to %s is remote: brench does not fetch it unless you pass --allow-remote-refs (private addresses also need --allow-private)", loc)
		}
		data, err = l.o.Fetch(loc)
	} else {
		data, err = l.o.ReadFile(loc)
	}
	if err != nil {
		return nil, fmt.Errorf("$ref %s: %v", loc, err)
	}
	if len(data) > maxRefDocBytes {
		return nil, fmt.Errorf("$ref %s: larger than %d MiB", loc, maxRefDocBytes>>20)
	}
	d, err := parseDoc(data)
	if err != nil {
		return nil, fmt.Errorf("$ref %s: %v", loc, err)
	}
	l.docs[loc] = d
	return d, nil
}

// pointer follows a JSON pointer ("" or "/a/b") in doc.
func pointer(doc any, frag, where string) (any, error) {
	if frag == "" {
		return doc, nil
	}
	if !strings.HasPrefix(frag, "/") {
		return nil, fmt.Errorf("$ref %s: the part after # must be a JSON pointer such as #/components/schemas/Pet", where)
	}
	cur := doc
	for _, part := range strings.Split(frag[1:], "/") {
		if p, err := url.PathUnescape(part); err == nil {
			part = p
		}
		part = strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
		switch c := cur.(type) {
		case *omap:
			v, ok := c.m[part]
			if !ok {
				return nil, fmt.Errorf("$ref %s: %q not found", where, part)
			}
			cur = v
		case []any:
			var i int
			if _, err := fmt.Sscanf(part, "%d", &i); err != nil || i < 0 || i >= len(c) {
				return nil, fmt.Errorf("$ref %s: no element %q", where, part)
			}
			cur = c[i]
		default:
			return nil, fmt.Errorf("$ref %s: %q is not inside an object", where, part)
		}
	}
	return cur, nil
}

// walk inlines the external refs under v, a node of the document at loc.
func (l *refLoader) walk(v any, loc string) (any, error) {
	switch x := v.(type) {
	case []any:
		for i, e := range x {
			r, err := l.walk(e, loc)
			if err != nil {
				return nil, err
			}
			x[i] = r
		}
		return x, nil
	case *omap:
		if ref, ok := x.m["$ref"].(string); ok {
			return l.ref(ref, loc)
		}
		if l.walked[x] {
			return x, nil
		}
		l.walked[x] = true
		for _, k := range x.keys {
			r, err := l.walk(x.m[k], loc)
			if err != nil {
				return nil, err
			}
			x.m[k] = r
		}
		return x, nil
	}
	return v, nil
}

func (l *refLoader) ref(ref, loc string) (any, error) {
	file, frag, _ := strings.Cut(ref, "#")
	target := loc
	if file != "" {
		var err error
		if target, err = l.join(loc, file); err != nil {
			return nil, err
		}
	}
	if target == l.root && l.root != "" || (file == "" && loc == l.root) {
		// A local ref of the root document: followed lazily.
		return &omap{keys: []string{"$ref"}, m: map[string]any{"$ref": "#" + frag}}, nil
	}
	key := target + "#" + frag
	if r, ok := l.resolved[key]; ok {
		return r, nil
	}
	doc, err := l.load(target)
	if err != nil {
		return nil, err
	}
	node, err := pointer(doc, frag, ref)
	if err != nil {
		return nil, err
	}
	if l.active[key] {
		return node, nil // a cycle: point back at the node being resolved
	}
	l.active[key] = true
	r, err := l.walk(node, target)
	delete(l.active, key)
	if err != nil {
		return nil, err
	}
	l.resolved[key] = r
	return r, nil
}

// inlineRefs resolves every external $ref in root (the document at path).
func inlineRefs(root *omap, o OpenAPIOptions) error {
	loc := o.Path
	if loc != "" && !isRemote(loc) {
		if abs, err := filepath.Abs(loc); err == nil {
			loc = abs
		}
	}
	l := &refLoader{root: loc, o: o, docs: map[string]any{}, resolved: map[string]any{}, active: map[string]bool{}, walked: map[*omap]bool{}}
	if loc != "" {
		l.docs[loc] = root
	}
	_, err := l.walk(root, loc)
	return err
}
