package loadtest

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"text/template"
	"text/template/parse"
)

// URL templates escape what they insert. A value from test data, an
// extract or a random pick is text, not URL syntax: a space, & or # in it
// must not end the path or start a new query parameter. So every action of
// a URL template that prints a value is escaped for where it stands:
//
//   - in the path: as one path segment (url.PathEscape; a / becomes %2F)
//   - in the query: as a query key or value (url.QueryEscape)
//   - before the path (scheme, host) and in the fragment: as written
//
// Actions that already choose an encoding are left alone: urlquery,
// pathescape, queryescape, relpath and slice (both give a ready path, as
// for a Location header) and raw, which inserts a value as it is. Bodies
// and headers are never escaped.
//
// The rewrite happens once, when the plan is prepared: each escaped action
// is wrapped in two marker text nodes. text/template writes a text node's
// bytes with one Write of the node's own slice, so the output writer
// (urlWriter) knows a marker by its address, never by its bytes, and
// escapes what is written between them byte by byte into the sender's
// buffer. A value cannot fake a marker, and no function call or allocation
// is added per request (a template function would cost a reflect call and
// a boxed argument per action, about twice the render time).

// escapeFuncs are the escaping functions templates can call, and the ones
// the URL rewrite appends.
var escapeFuncs = template.FuncMap{
	"pathescape":  func(v any) string { return url.PathEscape(tmplString(v)) },
	"queryescape": func(v any) string { return url.QueryEscape(tmplString(v)) },
	"raw":         func(v any) string { return tmplString(v) },
}

// tmplString prints v the way a template action does ("<no value>" for an
// unset value).
func tmplString(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case nil:
		return "<no value>"
	}
	return fmt.Sprint(v)
}

// urlChosen are functions whose output is already URL text (or asked to be
// inserted raw): an action that calls one is not escaped again.
var urlChosen = map[string]bool{
	"urlquery": true, "pathescape": true, "queryescape": true,
	"raw": true, "relpath": true, "slice": true,
}

type urlPart int

const (
	partPrefix   urlPart = iota // scheme and host: inserted as written
	partPath                    // path segment
	partQuery                   // query key or value
	partFragment                // not sent: as written
)

// urlPartAfter is the part of a URL that text written so far ends in.
func urlPartAfter(prefix string) urlPart {
	rest := prefix
	if i := strings.Index(prefix, "://"); i >= 0 {
		rest = prefix[i+3:]
		j := strings.IndexAny(rest, "/?#")
		if j < 0 {
			return partPrefix
		}
		rest = rest[j:]
	} else if !strings.HasPrefix(prefix, "/") {
		return partPrefix // no scheme yet: a template that writes the base
	}
	switch {
	case strings.Contains(rest, "#"):
		return partFragment
	case strings.Contains(rest, "?"):
		return partQuery
	}
	return partPath
}

// errURLSubTemplate: a URL template that defines or calls a named template.
// The call's output would skip the escaping above (the rewrite sees only
// the URL's own actions), and no URL needs one.
var errURLSubTemplate = errors.New("{{define}}, {{template}} and {{block}} cannot be used in a URL (their output would not be escaped): write the actions in the URL itself, with raw where a value already is URL text")

// checkURLTemplate refuses what a URL template cannot do: choose the
// scheme, host or port (brench checks the target before the run and every
// request goes to that host), or use named templates. Text that does not
// parse as a template is sent as written, as compileTemplate does.
func checkURLTemplate(raw string) error {
	i := strings.Index(raw, "{{")
	if i < 0 {
		return nil
	}
	if urlPartAfter(raw[:i]) == partPrefix {
		return fmt.Errorf("URL %q: the scheme, host and port cannot come from a template: brench checks the target before the run. Write them out and put templates after the host, for example https://api.example.com/users/{{.Data.id}}; to send a host name to other addresses use --connect-to or --resolve (connection.connectTo, connection.resolve)", RedactTarget(raw))
	}
	if t := compileTemplate("url", raw); t != nil && usesSubTemplates(t) {
		return fmt.Errorf("URL %q: %w", RedactTarget(raw), errURLSubTemplate)
	}
	return nil
}

// usesSubTemplates reports whether t defines a named template or calls one.
func usesSubTemplates(t *template.Template) bool {
	if len(t.Templates()) > 1 || (len(t.Templates()) == 1 && t.Templates()[0] != t) {
		return true
	}
	var walk func(n parse.Node) bool
	walk = func(n parse.Node) bool {
		switch n := n.(type) {
		case *parse.TemplateNode:
			return true
		case *parse.ListNode:
			if n == nil {
				return false
			}
			for _, c := range n.Nodes {
				if walk(c) {
					return true
				}
			}
		case *parse.IfNode:
			return walk(n.List) || walk(n.ElseList)
		case *parse.WithNode:
			return walk(n.List) || walk(n.ElseList)
		case *parse.RangeNode:
			return walk(n.List) || walk(n.ElseList)
		}
		return false
	}
	return t.Tree != nil && walk(t.Root)
}

// escapeURLTemplate rewrites t's printing actions to escape their value for
// the part of the URL they stand in (see above).
func escapeURLTemplate(t *template.Template) {
	if t == nil || t.Tree == nil {
		return
	}
	escapeList(t.Tree, t.Root, "")
}

// escapeList walks list in document order. prefix is the literal text of
// the URL before it; the literal text after it is returned. Branches of if,
// with and range each start from prefix; the longer result goes on (a URL
// only moves forward: host, path, query, fragment).
func escapeList(tree *parse.Tree, list *parse.ListNode, prefix string) string {
	if list == nil {
		return prefix
	}
	out := make([]parse.Node, 0, len(list.Nodes))
	for _, n := range list.Nodes {
		switch n := n.(type) {
		case *parse.TextNode:
			prefix += string(n.Text)
		case *parse.ActionNode:
			out = append(out, escapeAction(tree, n, urlPartAfter(prefix))...)
			continue
		case *parse.IfNode:
			prefix = later(escapeList(tree, n.List, prefix), escapeList(tree, n.ElseList, prefix))
		case *parse.WithNode:
			prefix = later(escapeList(tree, n.List, prefix), escapeList(tree, n.ElseList, prefix))
		case *parse.RangeNode:
			prefix = later(escapeList(tree, n.List, prefix), escapeList(tree, n.ElseList, prefix))
		}
		out = append(out, n)
	}
	list.Nodes = out
	return prefix
}

func later(a, b string) string {
	if urlPartAfter(b) > urlPartAfter(a) {
		return b
	}
	return a
}

// Marker text nodes. Their bytes are never written; only the slices'
// addresses matter, so each is a distinct one-byte array.
var (
	markPath  = []byte{0}
	markQuery = []byte{1}
	markEnd   = []byte{2}
)

func isMark(p, mark []byte) bool { return len(p) == 1 && &p[0] == &mark[0] }

// escapeAction returns the nodes that replace a: a itself, or a between
// the markers of part.
func escapeAction(tree *parse.Tree, a *parse.ActionNode, part urlPart) []parse.Node {
	keep := []parse.Node{a}
	if a.Pipe == nil || len(a.Pipe.Decl) > 0 || len(a.Pipe.Cmds) == 0 {
		return keep // {{$x := ...}} prints nothing
	}
	var open []byte
	switch part {
	case partPath:
		open = markPath
	case partQuery:
		open = markQuery
	default:
		return keep
	}
	for _, c := range a.Pipe.Cmds {
		if len(c.Args) > 0 {
			if id, ok := c.Args[0].(*parse.IdentifierNode); ok && urlChosen[id.Ident] {
				return keep
			}
		}
	}
	return []parse.Node{markNode(tree, a.Pos, open), a, markNode(tree, a.Pos, markEnd)}
}

func markNode(tree *parse.Tree, pos parse.Pos, mark []byte) *parse.TextNode {
	return &parse.TextNode{NodeType: parse.NodeText, Pos: pos, Text: mark}
}

// escapeMode is what urlWriter does with the bytes it is given.
type escapeMode uint8

const (
	modeRaw escapeMode = iota
	modePath
	modeQuery
)

// urlWriter writes template output into buf, escaping the bytes written
// between markers. It is the writer of every render (body and header
// templates have no markers, so they pass through).
type urlWriter struct {
	buf  *bytes.Buffer
	mode escapeMode
	// max, when > 0, ends the render once buf holds more: a template that
	// loops ({{range 1000000000}}) must not grow without bound.
	max int
}

// errRenderLimit ends a render whose output is over its limit; the request
// is not sent and counts as errCatRenderLimit.
var errRenderLimit = errors.New("template output over the limit")

const errCatRenderLimit = "template output over MAX_BODY_BYTES"

func (w *urlWriter) Write(p []byte) (int, error) {
	if w.max > 0 && w.buf.Len()+len(p) > w.max {
		return 0, errRenderLimit
	}
	switch {
	case isMark(p, markPath):
		w.mode = modePath
		return 1, nil
	case isMark(p, markQuery):
		w.mode = modeQuery
		return 1, nil
	case isMark(p, markEnd):
		w.mode = modeRaw
		return 1, nil
	}
	switch w.mode {
	case modePath:
		escapeInto(w.buf, p, &pathKeep, false)
	case modeQuery:
		escapeInto(w.buf, p, &queryKeep, true)
	default:
		w.buf.Write(p)
	}
	return len(p), nil
}

// pathKeep and queryKeep are the bytes url.PathEscape and url.QueryEscape
// leave as they are (TestEscapeTablesMatchNetURL).
var pathKeep, queryKeep = func() (pk, qk [256]bool) {
	for b := range 256 {
		c := string([]byte{byte(b)})
		pk[b] = url.PathEscape(c) == c
		qk[b] = url.QueryEscape(c) == c
	}
	return
}()

const upperHex = "0123456789ABCDEF"

// escapeInto appends p to buf with the bytes keep does not list written as
// %XX (a space as + when plus is set), the way net/url escapes.
func escapeInto(buf *bytes.Buffer, p []byte, keep *[256]bool, plus bool) {
	start := 0
	for i, c := range p {
		if keep[c] {
			continue
		}
		buf.Write(p[start:i])
		if plus && c == ' ' {
			buf.WriteByte('+')
		} else {
			buf.Write([]byte{'%', upperHex[c>>4], upperHex[c&15]})
		}
		start = i + 1
	}
	buf.Write(p[start:])
}
