package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// formField is one part of a multipart body made from request items:
// field=value (text) or field@file (a file upload).
type formField struct {
	name, value string
	file, ctype string // set for an upload
}

// multipartForm builds a multipart/form-data body. The boundary is derived
// from the content, so the same items give the same body. A file's {{ is
// written so templates send it as it is.
func multipartForm(fields []formField) (body, boundary string) {
	h := sha256.New()
	for _, f := range fields {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00", f.name, f.file, f.ctype, f.value)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	for i := 0; ; i++ {
		boundary = "------------------------brench" + sum[i%40:i%40+24]
		clash := false
		for _, f := range fields {
			if strings.Contains(f.value, boundary) {
				clash = true
			}
		}
		if !clash {
			break
		}
		next := sha256.Sum256([]byte(sum))
		sum = hex.EncodeToString(next[:])
	}
	q := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "%0D", "\n", "%0A").Replace
	var b strings.Builder
	for _, f := range fields {
		b.WriteString("--" + boundary + "\r\n")
		b.WriteString(`Content-Disposition: form-data; name="` + q(f.name) + `"`)
		v := f.value
		if f.file != "" {
			b.WriteString(`; filename="` + q(f.file) + `"` + "\r\nContent-Type: " + f.ctype)
			if strings.Contains(v, "{{") {
				v = strings.ReplaceAll(v, "{{", `{{"{{"}}`) // file bytes are not a template
			}
		}
		b.WriteString("\r\n\r\n" + v + "\r\n")
	}
	b.WriteString("--" + boundary + "--\r\n")
	return b.String(), boundary
}

// unescapeKey drops the backslashes of \[ and \] in a field name.
func unescapeKey(k string) string {
	return strings.NewReplacer(`\[`, "[", `\]`, "]").Replace(k)
}

// keyPath reads a field name as httpie's nested JSON path:
// user[name] -> "user", "name"; tags[] -> "tags", append; items[1] ->
// "items", 1; [] -> a top-level list. A name without [ is one key. \[
// and \] are literal brackets.
type keyStep struct {
	key    string
	index  int  // for a list step: the index, or -1 to append
	isList bool // the step indexes a list
}

func keyPath(raw string) ([]keyStep, error) {
	var steps []keyStep
	var cur strings.Builder
	i := 0
	// The first key, up to the first unescaped [.
	for i < len(raw) {
		c := raw[i]
		if c == '\\' && i+1 < len(raw) && (raw[i+1] == '[' || raw[i+1] == ']') {
			cur.WriteByte(raw[i+1])
			i += 2
			continue
		}
		if c == '[' {
			break
		}
		cur.WriteByte(c)
		i++
	}
	if cur.Len() > 0 {
		steps = append(steps, keyStep{key: cur.String()})
	}
	for i < len(raw) {
		if raw[i] != '[' {
			return nil, fmt.Errorf("field %q: after ] want [ (a nested key such as user[name] or tags[]); write \\[ for a literal bracket", unescapeKey(raw))
		}
		end := strings.IndexByte(raw[i:], ']')
		if end < 0 {
			return nil, fmt.Errorf("field %q: a [ without its ]; write \\[ for a literal bracket", unescapeKey(raw))
		}
		in := raw[i+1 : i+end]
		i += end + 1
		switch n, err := strconv.Atoi(in); {
		case in == "":
			steps = append(steps, keyStep{isList: true, index: -1})
		case err == nil && n >= 0:
			if n > 1000 {
				return nil, fmt.Errorf("field %q: index %d is over 1000", unescapeKey(raw), n)
			}
			steps = append(steps, keyStep{isList: true, index: n})
		default:
			steps = append(steps, keyStep{key: in})
		}
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("field %q has no name", raw)
	}
	return steps, nil
}

// jnode is a JSON value built from fields, keeping the order keys were given.
type jnode struct {
	keys []string
	obj  map[string]*jnode
	arr  []*jnode
	list bool
	raw  string // a leaf: compact JSON
	leaf bool
}

func (n *jnode) kind() string {
	switch {
	case n.leaf:
		return "a value"
	case n.list:
		return "a list"
	case n.obj != nil:
		return "an object"
	}
	return ""
}

// nestedJSON builds the JSON body from fields (name, compact JSON value).
func nestedJSON(fields [][2]string) (string, error) {
	root := &jnode{}
	for _, f := range fields {
		steps, err := keyPath(f[0])
		if err != nil {
			return "", err
		}
		if err := root.set(steps, 0, f[1], unescapeKey(f[0])); err != nil {
			return "", err
		}
	}
	var b strings.Builder
	root.write(&b)
	return b.String(), nil
}

// set puts val at steps[i:] below n.
func (n *jnode) set(steps []keyStep, i int, val, name string) error {
	s := steps[i]
	last := i == len(steps)-1
	var child *jnode
	if s.isList {
		if n.obj != nil || n.leaf {
			return fmt.Errorf("field %q: %s is %s, not a list", name, pathText(steps[:i]), n.kind())
		}
		n.list = true
		idx := s.index
		if idx < 0 {
			idx = len(n.arr)
		}
		for len(n.arr) <= idx {
			n.arr = append(n.arr, nil)
		}
		if n.arr[idx] == nil {
			if last {
				n.arr[idx] = &jnode{leaf: true, raw: val}
				return nil
			}
			n.arr[idx] = &jnode{}
		} else if last {
			return fmt.Errorf("field %q is given twice", name)
		}
		child = n.arr[idx]
	} else {
		if n.list || n.leaf {
			return fmt.Errorf("field %q: %s is %s, not an object", name, pathText(steps[:i]), n.kind())
		}
		if n.obj == nil {
			n.obj = map[string]*jnode{}
		}
		c, ok := n.obj[s.key]
		if !ok {
			n.keys = append(n.keys, s.key)
			if last {
				n.obj[s.key] = &jnode{leaf: true, raw: val}
				return nil
			}
			c = &jnode{}
			n.obj[s.key] = c
		} else if last {
			return fmt.Errorf("field %q is given twice", name)
		}
		child = c
	}
	if child.leaf {
		return fmt.Errorf("field %q: %s is %s, not an object or a list", name, pathText(steps[:i+1]), child.kind())
	}
	return child.set(steps, i+1, val, name)
}

func pathText(steps []keyStep) string {
	if len(steps) == 0 {
		return "the body"
	}
	var b strings.Builder
	for i, s := range steps {
		switch {
		case s.isList && s.index < 0:
			b.WriteString("[]")
		case s.isList:
			b.WriteString("[" + strconv.Itoa(s.index) + "]")
		case i == 0:
			b.WriteString(s.key)
		default:
			b.WriteString("[" + s.key + "]")
		}
	}
	return b.String()
}

func (n *jnode) write(b *strings.Builder) {
	switch {
	case n == nil:
		b.WriteString("null")
	case n.leaf:
		b.WriteString(n.raw)
	case n.list:
		b.WriteByte('[')
		for i, c := range n.arr {
			if i > 0 {
				b.WriteByte(',')
			}
			c.write(b)
		}
		b.WriteByte(']')
	default:
		b.WriteByte('{')
		for i, k := range n.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			b.Write(kb)
			b.WriteByte(':')
			n.obj[k].write(b)
		}
		b.WriteByte('}')
	}
}
