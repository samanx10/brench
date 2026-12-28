package cli

import (
	"io"
	"strings"
	"unicode/utf8"

	"github.com/samanx10/brench/internal/tui"
)

// The terminal report, the quickstart explanation and the start screen are
// laid out for 80 columns. On a narrower terminal the terminal itself would
// break every long line at the edge, mid-word and back at column 0, which is
// hard to read at 60 columns. reflow re-wraps only the lines that do not
// fit: on spaces, with continuation lines under the line's last column (the
// description after a label and a value), so tables stay tables.

// printReflowed writes text to w, re-wrapped to w's width when w is a
// terminal of known size, as is otherwise.
func (a *App) printReflowed(w io.Writer, text string) {
	io.WriteString(w, reflow(text, a.lineWidth(w)))
}

// reflowMinColumn is the narrowest a wrapped column may be; a line whose
// last column would be narrower wraps under its indent instead.
const reflowMinColumn = 20

// reflow re-wraps the lines of text wider than width (visible columns, SGR
// escapes ignored). width <= 0 leaves text as it is.
func reflow(text string, width int) string {
	if width <= 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if tui.VisibleWidth(l) <= width {
			out = append(out, l)
			continue
		}
		// A prose line cut mid-sentence (at 74 columns) carries on in the
		// next line: re-wrap the sentence as one, not line by line.
		if isCommand(l) || (i > 0 && continuesCommand(lines[i-1])) {
			out = append(out, l) // a command stays whole so it can be copied
			continue
		}
		for continues(l, lines, i) {
			i++
			l = strings.TrimRight(l, " ") + " " + strings.TrimSpace(lines[i])
		}
		out = append(out, reflowLine(l, width)...)
	}
	return strings.Join(out, "\n")
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

// reflowJoinWidth: a line at least this wide was wrapped by its writer (the
// report wraps prose at 74 columns plus its indent), so the line under it
// may be the rest of its sentence; shorter lines are whole facts.
const reflowJoinWidth = 68

// continues reports whether lines[i+1] carries on the text of l (lines[i],
// possibly already joined): l was wrapped by its writer mid-sentence and the
// next line is prose starting where l's text column (or a list item's or a
// "Next:" label's hanging indent) starts.
func continues(l string, lines []string, i int) bool {
	if i+1 >= len(lines) || endsSentence(l) || tui.VisibleWidth(lines[i]) < reflowJoinWidth {
		return false
	}
	n := lines[i+1]
	if strings.TrimSpace(n) == "" || !isProse(n) || isCommand(n) {
		return false
	}
	in, col := indentOf(n), textColumn(l)
	if in == col {
		return true
	}
	t := strings.TrimSpace(tui.StripANSI(l))
	if in == col+2 && listMarker(t) {
		return true // a list item's second line
	}
	if k := strings.Index(t, ": "); k > 0 && k < 12 && in == indentOf(l)+k+2 {
		return true // "Next: ..." hangs under its text
	}
	return false
}

// textColumn is where l's last column starts: after its last run of two or
// more spaces, or its indent for plain prose. A line below that starts
// exactly there continues the same text.
func textColumn(l string) int {
	p := []rune(tui.StripANSI(l))
	col := indentOf(string(p))
	for i := col + 2; i < len(p); i++ {
		if p[i] != ' ' && p[i-1] == ' ' && p[i-2] == ' ' {
			col = i
		}
	}
	return col
}

// isCommand: a line that is one brench command line, or a modeline to
// paste (# yaml-language-server: ...), copied as a whole.
func isCommand(l string) bool {
	t := strings.TrimSpace(tui.StripANSI(l))
	if strings.HasPrefix(t, "# yaml-language-server:") {
		return true
	}
	return strings.HasPrefix(t, "brench ") && isProse(l) && strings.Contains(t, " -")
}

// continuesCommand: l ends in a shell line continuation, so the next line
// is the rest of a command and stays whole too.
func continuesCommand(l string) bool {
	return strings.HasSuffix(strings.TrimRight(tui.StripANSI(l), " "), " \\")
}

// isProse: no column gap (two spaces) after the indent.
func isProse(l string) bool {
	return !strings.Contains(strings.TrimSpace(tui.StripANSI(l)), "  ")
}

func endsSentence(l string) bool {
	t := strings.TrimSpace(tui.StripANSI(l))
	return t == "" || strings.ContainsAny(t[len(t)-1:], ".:!?")
}

// reflowLine wraps one line that is wider than width.
func reflowLine(l string, width int) []string {
	cells := cellsOf(l)
	indent := 0
	for indent < len(cells) && cells[indent].r == ' ' {
		indent++
	}
	// The hanging column: the start of the last column (text after a run
	// of two or more spaces) that leaves reflowMinColumn to write in.
	hang, last := -1, -1
	for i := indent + 2; i < len(cells); i++ {
		if cells[i].r != ' ' && cells[i-1].r == ' ' && cells[i-2].r == ' ' {
			last = i
			if i <= width-reflowMinColumn {
				hang = i
			}
		}
	}
	if last > 0 && last != hang {
		// a column too far right to wrap under: the description moves to
		// its own lines, indented under the label
		left := strings.TrimRight(cellsString(cells[:last]), " ")
		if tui.VisibleWidth(left) <= width {
			desc := strings.Repeat(" ", indent+4) + cellsString(cells[last:])
			return append([]string{left}, reflow(desc, width))
		}
	}
	var head string
	var rest []rcell
	contIndent := indent + 2
	if hang > 0 {
		head = cellsString(cells[:hang])
		rest = cells[hang:]
		contIndent = hang
	} else {
		head = cellsString(cells[:indent])
		rest = cells[indent:]
		if t := strings.TrimSpace(tui.StripANSI(l)); isProse(l) && !listMarker(t) && !strings.HasPrefix(t, "[") {
			contIndent = indent // a paragraph, not a list item
		}
	}
	words := keepUnits(splitWords(rest))
	var lines []string
	cur, curW := head, tui.VisibleWidth(head)
	fresh := true // nothing after the prefix yet
	for _, w := range words {
		ww := tui.VisibleWidth(w)
		sep := 1
		if fresh {
			sep = 0
		}
		if curW+sep+ww > width && ww > width-contIndent {
			// a URL or path longer than any continuation line
			lines = append(lines, longToken(&cur, w, contIndent, width)...)
			curW, fresh = contIndent, true
			continue
		}
		if !fresh && curW+1+ww > width {
			lines = append(lines, strings.TrimRight(cur, " "))
			cur, curW, fresh = strings.Repeat(" ", contIndent), contIndent, true
		}
		if !fresh {
			cur += " "
			curW++
		}
		cur += w
		curW += ww
		fresh = false
	}
	if fresh && len(lines) > 0 && tui.StripANSI(strings.TrimSpace(cur)) == "" {
		return lines // the line ended with a long token
	}
	return append(lines, strings.TrimRight(cur, " "))
}

// longToken lays out a word too long for a continuation line, such as a URL
// or a file path: it goes on a line of its own, never split, so it copies
// whole. It starts at indent when it fits there, further left when that
// makes it fit, and at column 0 when nothing does (the terminal then breaks
// it at the edge, which still copies as one line). cur, the line being
// built, is flushed first and reset to a blank continuation line. Colour
// escapes in a blank cur are kept in front of the token.
func longToken(cur *string, w string, indent, width int) []string {
	var out []string
	if t := strings.TrimSpace(tui.StripANSI(*cur)); t != "" {
		out = append(out, strings.TrimRight(*cur, " "))
	} else {
		w = sgrRun(*cur) + w
	}
	at := min(indent, max(width-tui.VisibleWidth(w), 0))
	*cur = strings.Repeat(" ", indent)
	return append(out, strings.Repeat(" ", at)+w)
}

// sgrRun is the escape sequences in s, without the text.
func sgrRun(s string) string {
	var b strings.Builder
	for _, c := range cellsOf(s) {
		b.WriteString(c.pre)
	}
	return b.String()
}

// rcell is one visible rune with any escape sequences written before it.
type rcell struct {
	pre string // SGR escapes before the rune
	r   rune
}

// cellsOf splits l into visible cells; escapes at the very end are kept on
// a final cell with rune 0, so a closing reset is never lost.
func cellsOf(l string) []rcell {
	var cells []rcell
	var pre strings.Builder
	for i := 0; i < len(l); {
		if j := tui.OSCEnd(l, i); j > i { // a hyperlink takes no columns
			pre.WriteString(l[i:j])
			i = j
			continue
		}
		if l[i] == 0x1b && i+1 < len(l) && l[i+1] == '[' {
			j := i + 2
			for j < len(l) && (l[j] < 0x40 || l[j] > 0x7e) {
				j++
			}
			pre.WriteString(l[i:min(j+1, len(l))])
			i = j + 1
			continue
		}
		r, sz := utf8.DecodeRuneInString(l[i:])
		cells = append(cells, rcell{pre: pre.String(), r: r})
		pre.Reset()
		i += sz
	}
	if pre.Len() > 0 {
		cells = append(cells, rcell{pre: pre.String()})
	}
	return cells
}

func cellsString(cs []rcell) string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteString(c.pre)
		if c.r != 0 {
			b.WriteRune(c.r)
		}
	}
	return b.String()
}

// splitWords splits cells on spaces; escapes stay with the word they touch.
func splitWords(cs []rcell) []string {
	var words []string
	var b strings.Builder
	has := false
	for _, c := range cs {
		if c.r == ' ' {
			if c.pre != "" {
				b.WriteString(c.pre)
			}
			if has {
				words = append(words, b.String())
				b.Reset()
				has = false
			}
			continue
		}
		b.WriteString(c.pre)
		if c.r != 0 {
			b.WriteRune(c.r)
			has = true
		}
	}
	if b.Len() > 0 {
		if has || len(words) == 0 {
			words = append(words, b.String())
		} else {
			words[len(words)-1] += b.String() // trailing escapes
		}
	}
	return words
}

// reflowUnits are words that never start a line after a number: "184 ms"
// stays together.
var reflowUnits = map[string]bool{"ms": true, "s": true, "µs": true, "us": true, "req/s": true, "msg/s": true, "calls/s": true,
	"iterations/s": true, "tok/s": true, "KB": true, "MB": true, "GB": true, "B": true, "KiB": true, "MiB": true,
}

// isUnit: w is a unit, with any closing punctuation after it ("ms);").
func isUnit(w string) bool {
	return reflowUnits[strings.TrimRight(tui.StripANSI(w), ".,;:)]!?")]
}

func keepUnits(words []string) []string {
	out := words[:0:0]
	for _, w := range words {
		if n := len(out); n > 0 && isUnit(w) {
			p := tui.StripANSI(out[n-1])
			if p != "" && p[len(p)-1] >= '0' && p[len(p)-1] <= '9' {
				out[n-1] += " " + w
				continue
			}
		}
		out = append(out, w)
	}
	return out
}

// listMarker: t starts with a list bullet (·, -, *, •, !, ✓, ✗, ⚠). The
// first rune, not the first byte: most bullets are more than one byte.
func listMarker(t string) bool {
	r, n := utf8.DecodeRuneInString(t)
	// a marker and a space: "- item", not a flag ("-f - reads stdin")
	return strings.ContainsRune("!·-*•✓✗⚠", r) && strings.HasPrefix(t[n:], " ")
}
