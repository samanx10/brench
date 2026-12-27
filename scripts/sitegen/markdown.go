package main

// A small Markdown renderer for the brench docs: the CommonMark subset the
// guides use plus GitHub tables and alerts. It is not a full CommonMark
// implementation; it handles ATX headings (with GitHub-style anchors),
// paragraphs, bullet and ordered lists (nested, tight or loose), fenced code,
// block quotes and alerts (> [!NOTE]), pipe tables with alignment, thematic
// breaks, and inline code, emphasis, strikethrough, links, images,
// autolinks, backslash escapes and hard line breaks. Raw HTML is escaped.

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Heading is one heading of a rendered document.
type Heading struct {
	Level int
	ID    string
	Text  string // plain text
	HTML  string // inline HTML
}

// Doc is a rendered Markdown document.
type Doc struct {
	Title     string // plain text of the first level-1 heading
	TitleHTML string
	Lede      string // inline HTML of the first paragraph after the title
	LedeText  string
	Body      string // everything except the title and the lede
	Headings  []Heading
}

// Options control how a document is rendered.
type Options struct {
	// URL rewrites a link or image destination. Nil keeps it as written.
	URL func(dest string, image bool) string
	// Image may return width and height attributes for a rewritten image src.
	Image func(src string) (w, h int)
	// SplitLede moves the first paragraph after the title out of Body.
	SplitLede bool
}

// Render renders src.
func Render(src string, opt Options) *Doc {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\t", "    ")
	r := &renderer{opt: opt, ids: map[string]int{}}
	blocks := parseBlocks(stripComments(strings.Split(src, "\n")))
	d := &Doc{}
	// Title and lede.
	start := 0
	if len(blocks) > 0 && blocks[0].kind == bHeading && blocks[0].level == 1 {
		d.TitleHTML = r.inline(blocks[0].text)
		d.Title = plain(d.TitleHTML)
		start = 1
		if opt.SplitLede && len(blocks) > 1 && blocks[1].kind == bPara {
			d.Lede = r.inline(blocks[1].text)
			d.LedeText = plain(d.Lede)
			start = 2
		}
	}
	var b strings.Builder
	r.blocks(&b, blocks[start:], false)
	d.Body = b.String()
	d.Headings = r.heads
	return d
}

// ---------- blocks ----------

type blockKind int

const (
	bPara blockKind = iota
	bHeading
	bCode
	bQuote
	bList
	bTable
	bHR
)

type block struct {
	kind     blockKind
	level    int    // heading level
	text     string // paragraph / heading inline source, code text
	lang     string // code info string
	children []*block
	alert    string // NOTE, WARNING, ... for quotes
	ordered  bool
	start    int
	tight    bool
	items    [][]*block
	aligns   []string
	header   []string
	rows     [][]string
}

var (
	reHeading = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ ]+(.*?))?(?:[ ]+#+)?[ ]*$`)
	reFence   = regexp.MustCompile("^( {0,3})(`{3,}|~{3,})[ ]*([^`]*?)[ ]*$")
	reHR      = regexp.MustCompile(`^ {0,3}(?:(?:\*[ ]*){3,}|(?:-[ ]*){3,}|(?:_[ ]*){3,})$`)
	reQuote   = regexp.MustCompile(`^ {0,3}> ?(.*)$`)
	reItem    = regexp.MustCompile(`^( {0,3})([-*+]|[0-9]{1,9}[.)])( +|$)(.*)$`)
	reDelim   = regexp.MustCompile(`^ *\|? *:?-+:? *(?:\| *:?-+:? *)*\|? *$`)
	reAlert   = regexp.MustCompile(`^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\][ ]*$`)
)

// stripComments removes HTML comments (<!-- ... -->, on one line) outside
// fenced code blocks and code spans, so notes for maintainers in the
// Markdown never reach a page. A line that held only a comment is dropped.
func stripComments(lines []string) []string {
	out := lines[:0:0]
	fence := ""
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			out = append(out, line)
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = t[:3]
			out = append(out, line)
			continue
		}
		if !strings.Contains(line, "<!--") {
			out = append(out, line)
			continue
		}
		var b strings.Builder
		inCode := false
		for i := 0; i < len(line); i++ {
			if line[i] == '`' {
				inCode = !inCode
			}
			if !inCode && strings.HasPrefix(line[i:], "<!--") {
				if end := strings.Index(line[i+4:], "-->"); end >= 0 {
					i += 4 + end + 2
					continue
				}
			}
			b.WriteByte(line[i])
		}
		kept := strings.TrimRight(b.String(), " ")
		if isBlank(kept) {
			continue
		}
		out = append(out, kept)
	}
	return out
}

func isBlank(s string) bool { return strings.TrimSpace(s) == "" }

func indentOf(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

// startsBlock reports whether line starts a block that interrupts a paragraph.
func startsBlock(line string) bool {
	if reHeading.MatchString(line) || reFence.MatchString(line) || reHR.MatchString(line) || reQuote.MatchString(line) {
		return true
	}
	if m := reItem.FindStringSubmatch(line); m != nil && m[4] != "" {
		// An ordered item interrupts a paragraph only when it starts at 1.
		if c := m[2][0]; c >= '0' && c <= '9' {
			return m[2][:len(m[2])-1] == "1"
		}
		return true
	}
	return false
}

func isTableStart(lines []string, i int) bool {
	return i+1 < len(lines) && strings.Contains(lines[i], "|") && reDelim.MatchString(lines[i+1]) && strings.Contains(lines[i+1], "-")
}

func parseBlocks(lines []string) []*block {
	var out []*block
	for i := 0; i < len(lines); {
		line := lines[i]
		if isBlank(line) {
			i++
			continue
		}
		if m := reFence.FindStringSubmatch(line); m != nil {
			ind, fence, info := len(m[1]), m[2], m[3]
			var body []string
			i++
			for i < len(lines) {
				l := lines[i]
				t := strings.TrimLeft(l, " ")
				if indentOf(l) < 4 && strings.HasPrefix(t, fence[:1]) && strings.TrimRight(t, " ") == strings.Repeat(fence[:1], len(strings.TrimRight(t, " "))) && len(strings.TrimRight(t, " ")) >= len(fence) {
					i++
					break
				}
				k := min(indentOf(l), ind)
				body = append(body, l[k:])
				i++
			}
			lang := info
			if f := strings.Fields(info); len(f) > 0 {
				lang = f[0]
			}
			text := strings.Join(body, "\n")
			if len(body) > 0 {
				text += "\n"
			}
			out = append(out, &block{kind: bCode, lang: lang, text: text})
			continue
		}
		if m := reHeading.FindStringSubmatch(line); m != nil {
			out = append(out, &block{kind: bHeading, level: len(m[1]), text: strings.TrimSpace(m[2])})
			i++
			continue
		}
		if reHR.MatchString(line) {
			out = append(out, &block{kind: bHR})
			i++
			continue
		}
		if reQuote.MatchString(line) {
			var inner []string
			for i < len(lines) {
				if m := reQuote.FindStringSubmatch(lines[i]); m != nil {
					inner = append(inner, m[1])
				} else if !isBlank(lines[i]) && len(inner) > 0 && !isBlank(inner[len(inner)-1]) && !startsBlock(lines[i]) {
					inner = append(inner, lines[i]) // lazy continuation
				} else {
					break
				}
				i++
			}
			q := &block{kind: bQuote}
			if len(inner) > 0 {
				if m := reAlert.FindStringSubmatch(strings.TrimSpace(inner[0])); m != nil {
					q.alert = m[1]
					inner = inner[1:]
				}
			}
			q.children = parseBlocks(inner)
			out = append(out, q)
			continue
		}
		if isTableStart(lines, i) {
			t := &block{kind: bTable, header: splitRow(lines[i])}
			for _, c := range splitRow(lines[i+1]) {
				c = strings.TrimSpace(c)
				switch {
				case strings.HasPrefix(c, ":") && strings.HasSuffix(c, ":"):
					t.aligns = append(t.aligns, "center")
				case strings.HasSuffix(c, ":"):
					t.aligns = append(t.aligns, "right")
				case strings.HasPrefix(c, ":"):
					t.aligns = append(t.aligns, "left")
				default:
					t.aligns = append(t.aligns, "")
				}
			}
			i += 2
			for i < len(lines) && !isBlank(lines[i]) && strings.Contains(lines[i], "|") && !startsBlock(lines[i]) {
				row := splitRow(lines[i])
				for len(row) < len(t.header) {
					row = append(row, "")
				}
				t.rows = append(t.rows, row[:len(t.header)])
				i++
			}
			for len(t.aligns) < len(t.header) {
				t.aligns = append(t.aligns, "")
			}
			out = append(out, t)
			continue
		}
		if reItem.MatchString(line) {
			var l *block
			l, i = parseList(lines, i)
			out = append(out, l)
			continue
		}
		// Paragraph.
		var para []string
		for i < len(lines) && !isBlank(lines[i]) {
			if len(para) > 0 && (startsBlock(lines[i]) || isTableStart(lines, i)) {
				break
			}
			para = append(para, lines[i])
			i++
		}
		for k := range para {
			para[k] = strings.TrimLeft(para[k], " ")
		}
		out = append(out, &block{kind: bPara, text: strings.Join(para, "\n")})
	}
	return out
}

func markerKind(m string) string {
	if c := m[len(m)-1]; c == '.' || c == ')' {
		return string(c)
	}
	return m
}

func parseList(lines []string, i int) (*block, int) {
	first := reItem.FindStringSubmatch(lines[i])
	kind := markerKind(first[2])
	l := &block{kind: bList, tight: true}
	if kind == "." || kind == ")" {
		l.ordered = true
		l.start, _ = strconv.Atoi(first[2][:len(first[2])-1])
	}
	blankBetween := false
	for i < len(lines) {
		m := reItem.FindStringSubmatch(lines[i])
		if m == nil || markerKind(m[2]) != kind {
			break
		}
		if blankBetween {
			l.tight = false
		}
		w := len(m[1]) + len(m[2]) + len(m[3])
		if len(m[3]) > 4 { // content is indented code; keep one space
			w = len(m[1]) + len(m[2]) + 1
		}
		if m[4] == "" {
			w = len(m[1]) + len(m[2]) + 1
		}
		item := []string{m[4]}
		if len(m[3]) > 4 {
			item[0] = strings.Repeat(" ", len(m[3])-1) + m[4]
		}
		i++
		inFence := reFence.MatchString(item[0])
		for i < len(lines) {
			ln := lines[i]
			if isBlank(ln) {
				item = append(item, "")
				i++
				continue
			}
			if indentOf(ln) >= w {
				item = append(item, ln[w:])
				if reFence.MatchString(ln[w:]) {
					inFence = !inFence
				}
				i++
				continue
			}
			// Lazy continuation of a paragraph line.
			prev := item[len(item)-1]
			if !inFence && prev != "" && !startsBlock(ln) && !reItem.MatchString(ln) && !isTableStart(lines, i) {
				item = append(item, strings.TrimLeft(ln, " "))
				i++
				continue
			}
			break
		}
		// Trailing blank lines belong between items, not inside this one.
		trail := 0
		for len(item) > 0 && item[len(item)-1] == "" {
			item = item[:len(item)-1]
			trail++
		}
		blankBetween = trail > 0
		children := parseBlocks(item)
		if hasInteriorBlank(item) && len(children) > 1 {
			l.tight = false
		}
		l.items = append(l.items, children)
	}
	return l, i
}

// hasInteriorBlank reports a blank line between two blocks of an item,
// outside fenced code.
func hasInteriorBlank(item []string) bool {
	inFence := false
	for k, ln := range item {
		if reFence.MatchString(ln) {
			inFence = !inFence
		}
		if !inFence && ln == "" && k > 0 && k < len(item)-1 {
			// A blank directly before a nested list item still makes the item loose in
			// CommonMark only when it separates blocks of this item.
			next := item[k+1]
			if indentOf(next) == 0 || !reItem.MatchString(next) {
				return true
			}
		}
	}
	return false
}

func splitRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}
	var cells []string
	var cur strings.Builder
	for k := 0; k < len(s); k++ {
		if s[k] == '\\' && k+1 < len(s) && s[k+1] == '|' {
			cur.WriteByte('|')
			k++
			continue
		}
		if s[k] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(s[k])
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

// ---------- block rendering ----------

type renderer struct {
	opt   Options
	ids   map[string]int
	heads []Heading
}

func (r *renderer) blocks(b *strings.Builder, bs []*block, tight bool) {
	for k, bl := range bs {
		switch bl.kind {
		case bPara:
			if tight {
				b.WriteString(r.inline(bl.text))
				if k+1 < len(bs) && bs[k+1].kind == bPara {
					b.WriteString("\n")
				}
			} else {
				fmt.Fprintf(b, "<p>%s</p>\n", r.inline(bl.text))
			}
		case bHeading:
			h := r.inline(bl.text)
			id := r.uniqueID(slug(plain(h)))
			r.heads = append(r.heads, Heading{Level: bl.level, ID: id, Text: plain(h), HTML: h})
			fmt.Fprintf(b, "<h%d id=\"%s\">%s</h%d>\n", bl.level, id, h, bl.level)
		case bCode:
			if bl.lang != "" {
				fmt.Fprintf(b, "<pre><code class=\"language-%s\">%s</code></pre>\n", html.EscapeString(bl.lang), escape(strings.TrimSuffix(bl.text, "\n")))
			} else {
				fmt.Fprintf(b, "<pre><code>%s</code></pre>\n", escape(strings.TrimSuffix(bl.text, "\n")))
			}
		case bHR:
			b.WriteString("<hr>\n")
		case bQuote:
			switch bl.alert {
			case "":
				b.WriteString("<blockquote>\n")
				r.blocks(b, bl.children, false)
				b.WriteString("</blockquote>\n")
			default:
				class := "note"
				if bl.alert == "WARNING" || bl.alert == "CAUTION" {
					class = "warn"
				}
				var inner strings.Builder
				r.blocks(&inner, bl.children, false)
				fmt.Fprintf(b, "<div class=\"%s\" role=\"note\">%s</div>\n", class, strings.TrimSuffix(inner.String(), "\n"))
			}
		case bList:
			tag := "ul"
			open := "<ul>"
			if bl.ordered {
				tag = "ol"
				open = "<ol>"
				if bl.start != 1 {
					open = fmt.Sprintf("<ol start=\"%d\">", bl.start)
				}
			}
			b.WriteString(open)
			for _, it := range bl.items {
				b.WriteString("<li>")
				var inner strings.Builder
				r.blocks(&inner, it, bl.tight)
				s := inner.String()
				if !bl.tight {
					s = "\n" + s
				}
				b.WriteString(strings.TrimSuffix(s, "\n"))
				b.WriteString("</li>")
			}
			fmt.Fprintf(b, "</%s>\n", tag)
		case bTable:
			b.WriteString("<div class=\"table-wrap\"><table>\n<thead><tr>\n")
			for c, h := range bl.header {
				fmt.Fprintf(b, "<th%s>%s</th>\n", alignAttr(bl.aligns[c]), r.inline(h))
			}
			b.WriteString("</tr></thead><tbody>\n")
			for _, row := range bl.rows {
				b.WriteString("<tr>")
				for c, cell := range row {
					fmt.Fprintf(b, "<td%s>%s</td>", alignAttr(bl.aligns[c]), r.inline(cell))
				}
				b.WriteString("</tr>\n")
			}
			b.WriteString("</tbody></table></div>\n")
		}
	}
}

func alignAttr(a string) string {
	if a == "" {
		return ""
	}
	return ` style="text-align:` + a + `"`
}

func (r *renderer) uniqueID(id string) string {
	if id == "" {
		id = "section"
	}
	n := r.ids[id]
	r.ids[id] = n + 1
	if n == 0 {
		return id
	}
	return fmt.Sprintf("%s-%d", id, n)
}

// slug is GitHub's heading anchor: lower case, punctuation other than
// hyphens and underscores removed, spaces turned into hyphens.
func slug(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(c) || unicode.IsDigit(c) || c == '-' || c == '_':
			b.WriteRune(c)
		case c == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

var reTag = regexp.MustCompile(`<[^>]*>`)

// plain turns inline HTML into text.
func plain(h string) string {
	return html.UnescapeString(reTag.ReplaceAllString(h, ""))
}

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func escapeAttr(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// ---------- inlines ----------

// piece is a run of output HTML or an emphasis delimiter run.
type piece struct {
	html     string
	delim    byte // '*', '_', '~' or 0
	n, orig  int
	canOpen  bool
	canClose bool
	opens    []string // tags opened after this delimiter (innermost last)
	closes   []string // tags closed before this delimiter (innermost first)
}

const asciiPunct = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

func isPunct(r rune) bool {
	return r < 128 && strings.ContainsRune(asciiPunct, r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

func (r *renderer) inline(s string) string {
	var ps []*piece
	text := func(h string) {
		if n := len(ps); n > 0 && ps[n-1].delim == 0 {
			ps[n-1].html += h
			return
		}
		ps = append(ps, &piece{html: h})
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && s[i+1] == '\n':
			text("<br>\n")
			i += 2
		case c == '\\' && i+1 < len(s) && strings.IndexByte(asciiPunct, s[i+1]) >= 0:
			text(escape(s[i+1 : i+2]))
			i += 2
		case c == '`':
			n := run(s, i, '`')
			if end := findCodeClose(s, i+n, n); end >= 0 {
				code := strings.ReplaceAll(s[i+n:end], "\n", " ")
				if len(code) >= 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
					code = code[1 : len(code)-1]
				}
				text("<code>" + escape(code) + "</code>")
				i = end + n
			} else {
				text(s[i : i+n])
				i += n
			}
		case c == '!' && i+1 < len(s) && s[i+1] == '[':
			if label, dest, title, end, ok := parseLink(s, i+1); ok {
				src := r.url(dest, true)
				alt := plain(r.inline(label))
				attrs := ""
				if r.opt.Image != nil {
					if w, h := r.opt.Image(src); w > 0 && h > 0 {
						attrs = fmt.Sprintf(` width="%d" height="%d"`, w, h)
					}
				}
				if title != "" {
					attrs += ` title="` + escapeAttr(title) + `"`
				}
				text(fmt.Sprintf(`<img src="%s" alt="%s"%s loading="lazy" decoding="async">`, escapeAttr(src), escapeAttr(alt), attrs))
				i = end
			} else {
				text("!")
				i++
			}
		case c == '[':
			if label, dest, title, end, ok := parseLink(s, i); ok {
				t := ""
				if title != "" {
					t = ` title="` + escapeAttr(title) + `"`
				}
				text(fmt.Sprintf(`<a href="%s"%s>%s</a>`, escapeAttr(r.url(dest, false)), t, r.inline(label)))
				i = end
			} else {
				text("[")
				i++
			}
		case c == '<':
			if end := strings.IndexByte(s[i:], '>'); end > 0 {
				inner := s[i+1 : i+end]
				if reAutolink.MatchString(inner) {
					text(fmt.Sprintf(`<a href="%s">%s</a>`, escapeAttr(r.url(inner, false)), escape(inner)))
					i += end + 1
					continue
				}
				if reEmail.MatchString(inner) {
					text(fmt.Sprintf(`<a href="mailto:%s">%s</a>`, escapeAttr(inner), escape(inner)))
					i += end + 1
					continue
				}
			}
			text("&lt;")
			i++
		case c == '*' || c == '_' || c == '~':
			n := run(s, i, c)
			before, _ := utf8.DecodeLastRuneInString(s[:i])
			if i == 0 {
				before = ' '
			}
			after, _ := utf8.DecodeRuneInString(s[i+n:])
			if i+n >= len(s) {
				after = ' '
			}
			sb, sa := unicode.IsSpace(before), unicode.IsSpace(after)
			left := !sa && (!isPunct(after) || sb || isPunct(before))
			right := !sb && (!isPunct(before) || sa || isPunct(after))
			p := &piece{html: strings.Repeat(string(c), n), delim: c, n: n, orig: n}
			switch c {
			case '_':
				p.canOpen = left && (!right || isPunct(before))
				p.canClose = right && (!left || isPunct(after))
			case '~':
				p.canOpen, p.canClose = left && n == 2, right && n == 2
			default:
				p.canOpen, p.canClose = left, right
			}
			ps = append(ps, p)
			i += n
		case c == ' ' && strings.HasPrefix(s[i:], "  \n"):
			j := i
			for j < len(s) && s[j] == ' ' {
				j++
			}
			text("<br>\n")
			i = j + 1
		case c == '&':
			if m := reEntity.FindString(s[i:]); m != "" {
				text(m)
				i += len(m)
			} else {
				text("&amp;")
				i++
			}
		case c == '>':
			text("&gt;")
			i++
		default:
			j := i + 1
			for j < len(s) && !strings.ContainsRune("\\`![<*_~ &>", rune(s[j])) {
				j++
			}
			text(s[i:j])
			i = j
		}
	}
	emphasis(ps)
	var b strings.Builder
	for _, p := range ps {
		if p.delim == 0 {
			b.WriteString(p.html)
			continue
		}
		for _, t := range p.closes {
			b.WriteString(t)
		}
		b.WriteString(strings.Repeat(string(p.delim), p.n))
		for k := len(p.opens) - 1; k >= 0; k-- {
			b.WriteString(p.opens[k])
		}
	}
	return b.String()
}

var (
	reAutolink = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]{1,31}:[^\s<>]*$`)
	reEmail    = regexp.MustCompile(`^[A-Za-z0-9.!#$%&'*+/=?^_{|}~-]+@[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)
	reEntity   = regexp.MustCompile(`^&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{1,31});`)
)

// emphasis pairs delimiter runs (the CommonMark algorithm, simplified).
func emphasis(ps []*piece) {
	for ci := 0; ci < len(ps); ci++ {
		cl := ps[ci]
		for cl.delim != 0 && cl.canClose && cl.n > 0 {
			oi := -1
			for k := ci - 1; k >= 0; k-- {
				op := ps[k]
				if op.delim != cl.delim || !op.canOpen || op.n == 0 {
					continue
				}
				if (op.canClose || cl.canOpen) && (op.orig+cl.orig)%3 == 0 && (op.orig%3 != 0 || cl.orig%3 != 0) {
					continue
				}
				oi = k
				break
			}
			if oi < 0 {
				break
			}
			op := ps[oi]
			use := 1
			if op.n >= 2 && cl.n >= 2 {
				use = 2
			}
			tag := "em"
			if use == 2 {
				tag = "strong"
			}
			if cl.delim == '~' {
				tag = "del"
			}
			op.n -= use
			cl.n -= use
			op.opens = append(op.opens, "<"+tag+">")
			cl.closes = append(cl.closes, "</"+tag+">")
			for k := oi + 1; k < ci; k++ {
				if ps[k].delim != 0 {
					ps[k].canOpen, ps[k].canClose = false, false
				}
			}
		}
	}
}

func run(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

// findCodeClose finds a backtick run of exactly n starting at or after i.
func findCodeClose(s string, i, n int) int {
	for i < len(s) {
		k := strings.IndexByte(s[i:], '`')
		if k < 0 {
			return -1
		}
		i += k
		m := run(s, i, '`')
		if m == n {
			return i
		}
		i += m
	}
	return -1
}

// parseLink parses [label](dest "title") starting at s[i] == '['.
func parseLink(s string, i int) (label, dest, title string, end int, ok bool) {
	depth := 0
	j := i
	for ; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '`':
			n := run(s, j, '`')
			if e := findCodeClose(s, j+n, n); e >= 0 {
				j = e + n - 1
			} else {
				j += n - 1
			}
		case '[':
			depth++
		case ']':
			depth--
		}
		if depth == 0 {
			break
		}
	}
	if j >= len(s) || j+1 >= len(s) || s[j+1] != '(' {
		return "", "", "", 0, false
	}
	label = s[i+1 : j]
	k := j + 2
	for k < len(s) && (s[k] == ' ' || s[k] == '\n') {
		k++
	}
	if k < len(s) && s[k] == '<' {
		e := strings.IndexByte(s[k:], '>')
		if e < 0 {
			return "", "", "", 0, false
		}
		dest = s[k+1 : k+e]
		k += e + 1
	} else {
		start, par := k, 0
		for k < len(s) {
			ch := s[k]
			if ch == '\\' && k+1 < len(s) {
				k += 2
				continue
			}
			if ch == ' ' || ch == '\n' || ch < 0x20 {
				break
			}
			if ch == '(' {
				par++
			} else if ch == ')' {
				if par == 0 {
					break
				}
				par--
			}
			k++
		}
		dest = unescapeBackslash(s[start:k])
	}
	for k < len(s) && (s[k] == ' ' || s[k] == '\n') {
		k++
	}
	if k < len(s) && (s[k] == '"' || s[k] == '\'') {
		q := s[k]
		e := strings.IndexByte(s[k+1:], q)
		if e < 0 {
			return "", "", "", 0, false
		}
		title = s[k+1 : k+1+e]
		k += e + 2
		for k < len(s) && (s[k] == ' ' || s[k] == '\n') {
			k++
		}
	}
	if k >= len(s) || s[k] != ')' {
		return "", "", "", 0, false
	}
	return label, dest, title, k + 1, true
}

func unescapeBackslash(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for k := 0; k < len(s); k++ {
		if s[k] == '\\' && k+1 < len(s) && strings.IndexByte(asciiPunct, s[k+1]) >= 0 {
			k++
		}
		b.WriteByte(s[k])
	}
	return b.String()
}

func (r *renderer) url(dest string, image bool) string {
	if r.opt.URL != nil {
		return r.opt.URL(dest, image)
	}
	return dest
}
