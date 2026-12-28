package cli

import (
	"io"
	"strings"
	"sync"

	"github.com/samanx10/brench/internal/tui"
)

// Errors, notes and warnings go to stderr as one long line each. Left alone,
// a terminal narrower than the line breaks it at the last column, mid-word
// and back at column 0 ("add --m" / "essage TEXT"). msgWrapper sits in front
// of an interactive stderr and re-wraps every complete plain line that is
// wider than the terminal: on spaces, continuation lines indented two
// columns under the line's own indent. Everything else passes through
// untouched: partial writes (prompts, a line being built), "\r" progress
// lines, the live dashboard (cursor movement), GitHub "::error" commands and
// a line that is one brench command (so it can be copied whole).

// msgWrapper word-wraps complete lines written to an interactive terminal.
type msgWrapper struct {
	w     io.Writer
	width func() int // usable columns now; <= 0 writes as is

	mu  sync.Mutex
	col int // visible columns already on the cursor's line
}

// Unwrap is the terminal behind the wrapper (tui.File uses it).
func (m *msgWrapper) Unwrap() io.Writer { return m.w }

func (m *msgWrapper) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := string(p)
	width := 0
	if plainLines(s) {
		width = m.width()
	}
	if width <= 0 {
		m.track(s)
		return m.w.Write(p)
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	var b strings.Builder
	for i, l := range lines {
		start := 0
		if i == 0 {
			start = m.col
		}
		for _, o := range wrapMessage(l, width, start) {
			b.WriteString(o)
			b.WriteByte('\n')
		}
	}
	m.col = 0
	if _, err := io.WriteString(m.w, b.String()); err != nil {
		return 0, err
	}
	return len(p), nil
}

// track keeps col up to date after a write that went through as is.
func (m *msgWrapper) track(s string) {
	if i := strings.LastIndexAny(s, "\r\n"); i >= 0 {
		m.col = 0
		s = s[i+1:]
	}
	if strings.Contains(s, "\x1b") && !onlySGR(s) {
		m.col = 0 // cursor movement: position unknown, assume a fresh line
		return
	}
	m.col += tui.VisibleWidth(s)
}

// plainLines: s is one or more whole lines of text (colour escapes allowed),
// nothing that moves the cursor.
func plainLines(s string) bool {
	return strings.HasSuffix(s, "\n") && !strings.Contains(s, "\r") && onlySGR(s)
}

// onlySGR: every escape sequence in s is a colour (CSI ... m).
func onlySGR(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != 0x1b {
			continue
		}
		if i+1 >= len(s) || s[i+1] != '[' {
			return false
		}
		j := i + 2
		for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
			j++
		}
		if j >= len(s) || s[j] != 'm' {
			return false
		}
		i = j
	}
	return true
}

// wrapMessage breaks one line to width columns, the first line starting at
// column start. Continuation lines hang two columns in from the line's
// indent. A quoted 'brench ...' command stays on one line when it fits, a
// number keeps its unit, and a word longer than a continuation line (a URL,
// a path) goes on a line of its own, shifted left to fit when it can, never
// split.
func wrapMessage(l string, width, start int) []string {
	if start+tui.VisibleWidth(l) <= width || strings.HasPrefix(l, "::") || isCommand(l) {
		return []string{l}
	}
	cells := cellsOf(l)
	indent := 0
	for indent < len(cells) && cells[indent].r == ' ' {
		indent++
	}
	cont := indent + 2
	if cont > width/2 {
		cont = min(indent, width/2)
	}
	words := keepQuoted(keepUnits(splitWords(cells[indent:])), width-cont)
	var out []string
	cur := strings.Repeat(" ", indent)
	curW := start + indent
	fresh := true
	for _, w := range words {
		ww := tui.VisibleWidth(w)
		sep := 1
		if fresh {
			sep = 0
		}
		if curW+sep+ww > width && ww > width-cont {
			// a URL or path longer than any continuation line: a line of
			// its own, never split (see longToken)
			if strings.TrimSpace(tui.StripANSI(cur)) == "" && start > 0 && len(out) == 0 {
				out = append(out, "") // after a partial write: start a fresh line
			}
			out = append(out, longToken(&cur, w, cont, width)...)
			curW, fresh = cont, true
			continue
		}
		if !fresh && curW+1+ww > width {
			out = append(out, cur)
			cur, curW, fresh = strings.Repeat(" ", cont), cont, true
		}
		if !fresh {
			cur += " "
			curW++
		}
		cur += w
		curW += ww
		fresh = false
	}
	if fresh && len(out) > 0 && strings.TrimSpace(tui.StripANSI(cur)) == "" {
		return out
	}
	return append(out, cur)
}

// keepQuoted joins the words of a single-quoted span ('brench help run') into
// one unit when it is at most max columns wide, so a command to copy is not
// split across lines.
func keepQuoted(words []string, max int) []string {
	out := words[:0:0]
	for i := 0; i < len(words); i++ {
		w := words[i]
		p := tui.StripANSI(w)
		if strings.HasPrefix(p, "'") && strings.Count(p, "'") == 1 {
			j := i + 1
			for j < len(words) && strings.Count(tui.StripANSI(words[j]), "'") == 0 {
				j++
			}
			if j < len(words) {
				joined := strings.Join(words[i:j+1], " ")
				if tui.VisibleWidth(joined) <= max {
					out = append(out, joined)
					i = j
					continue
				}
			}
		}
		out = append(out, w)
	}
	return out
}

// wrapStderr puts a msgWrapper in front of w when w is an interactive
// terminal (TERM=dumb included: it wraps at 80 columns, see lineWidth);
// anything else (a file, a pipe, CI logs) is returned as is, so logs keep
// one message per line.
func (a *App) wrapStderr(w io.Writer) io.Writer {
	if _, ok := w.(*msgWrapper); ok {
		return w
	}
	if _, ok := tui.File(w); !ok || !a.isTTY(w) {
		return w
	}
	return &msgWrapper{w: w, width: func() int { return a.lineWidth(w) }}
}

// showHelp prints a help page to stdout, re-wrapped (flag descriptions hang
// under their column, examples stay whole) to the terminal's width, and to
// helpWidth when stdout is a pipe, a file or a wider terminal: help piped to
// less, a man page (scripts/mangen) or docs fits 80 columns too.
func (a *App) showHelp(text string) {
	a.printHelpPage(a.stdout, text)
}

// helpWidth is the widest a help page is printed.
const helpWidth = 80

// printHelpPage writes a help page to w at most helpWidth wide.
func (a *App) printHelpPage(w io.Writer, text string) {
	width := a.lineWidth(w)
	if width <= 0 || width > helpWidth {
		width = helpWidth
	}
	io.WriteString(w, reflow(text, width))
}
