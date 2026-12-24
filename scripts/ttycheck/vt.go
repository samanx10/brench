package main

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// vt is a small VT100/xterm screen emulator: enough of ECMA-48 to replay what
// brench's dashboard and Windows' ConPTY write (printable text, CR/LF/BS,
// cursor moves, erase in line/display, scrolling, SGR and private modes, OSC
// strings). It tracks what a real terminal would show plus a few counters the
// checks need.
type vt struct {
	cols, rows int
	cells      [][]rune
	x, y       int
	wrapNext   bool // cursor sits past the last column (deferred wrap)

	scrolls      int // lines scrolled off the top
	lastColHits  int // printable cells written into the last column
	wraps        int // automatic line wraps (text longer than the row)
	widest       int // rightmost column (1-based) any visible cell was written to
	cursorUps    int // CSI A sequences
	cursorPos    int // CSI H/f/d sequences
	eraseLines   int // CSI K
	eraseDisplay int // CSI J
	lineRewinds  int // CR after text, not followed by LF: a line redrawn in place

	back []string // lines scrolled off the top (scrollback)

	pend []byte // incomplete escape sequence or UTF-8 rune from the last write
}

func newVT(cols, rows int) *vt {
	t := &vt{cols: cols, rows: rows}
	t.cells = make([][]rune, rows)
	for i := range t.cells {
		t.cells[i] = blank(cols)
	}
	return t
}

func blank(n int) []rune {
	r := make([]rune, n)
	for i := range r {
		r[i] = ' '
	}
	return r
}

// Write feeds terminal output to the emulator.
func (t *vt) Write(p []byte) (int, error) {
	n := len(p)
	b := append(t.pend, p...)
	t.pend = nil
	for len(b) > 0 {
		used := t.step(b)
		if used == 0 { // incomplete sequence: keep it for the next write
			t.pend = append([]byte(nil), b...)
			break
		}
		b = b[used:]
	}
	return n, nil
}

// step consumes one token from b and returns its length, or 0 when b holds
// only the start of a token.
func (t *vt) step(b []byte) int {
	c := b[0]
	switch {
	case c == 0x1b:
		return t.escape(b)
	case c == '\r':
		if len(b) == 1 {
			return 0 // see whether a LF follows
		}
		if b[1] != '\n' && (t.x > 0 || t.wrapNext) {
			t.lineRewinds++
		}
		t.x, t.wrapNext = 0, false
	case c == '\n':
		t.lineFeed()
	case c == '\b':
		if t.x > 0 {
			t.x--
		}
		t.wrapNext = false
	case c == '\t':
		t.x = min((t.x/8+1)*8, t.cols-1)
	case c < 0x20 || c == 0x7f:
		// BEL and other controls: no visible effect.
	default:
		if !utf8.FullRune(b) {
			return 0
		}
		r, size := utf8.DecodeRune(b)
		t.put(r)
		return size
	}
	return 1
}

func (t *vt) put(r rune) {
	if t.wrapNext {
		t.wraps++
		t.x = 0
		t.lineFeed()
	}
	t.cells[t.y][t.x] = r
	if r != ' ' {
		t.widest = max(t.widest, t.x+1)
	}
	if t.x == t.cols-1 {
		if r != ' ' {
			t.lastColHits++
		}
		t.wrapNext = true
		return
	}
	t.x++
}

func (t *vt) lineFeed() {
	t.wrapNext = false
	if t.y == t.rows-1 {
		t.scrollUp(1)
		return
	}
	t.y++
}

func (t *vt) scrollUp(n int) {
	for i := 0; i < n; i++ {
		t.back = append(t.back, strings.TrimRight(string(t.cells[0]), " "))
		copy(t.cells, t.cells[1:])
		t.cells[t.rows-1] = blank(t.cols)
		t.scrolls++
	}
}

func (t *vt) escape(b []byte) int {
	if len(b) < 2 {
		return 0
	}
	switch b[1] {
	case '[':
		return t.csi(b)
	case ']', 'P', '_', '^': // OSC/DCS/APC/PM: skip to BEL or ST
		for i := 2; i < len(b); i++ {
			if b[i] == 0x07 {
				return i + 1
			}
			if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
				return i + 2
			}
		}
		return 0
	case '(', ')', '*', '+', '#', ' ': // charset and other two-byte forms
		if len(b) < 3 {
			return 0
		}
		return 3
	case 'M': // reverse index
		if t.y > 0 {
			t.y--
		}
		return 2
	case 'D':
		t.lineFeed()
		return 2
	case 'E':
		t.x = 0
		t.lineFeed()
		return 2
	default: // ESC 7, ESC 8, ESC =, ESC > ...: no visible effect we track
		return 2
	}
}

func (t *vt) csi(b []byte) int {
	i := 2
	for i < len(b) && (b[i] < 0x40 || b[i] > 0x7e) {
		i++
	}
	if i >= len(b) {
		return 0
	}
	final := b[i]
	raw := string(b[2:i])
	private := strings.HasPrefix(raw, "?") || strings.HasPrefix(raw, ">") || strings.HasPrefix(raw, "=")
	params := strings.Split(strings.TrimLeft(raw, "?>= "), ";")
	arg := func(k, def int) int {
		if k < len(params) {
			if n, err := strconv.Atoi(strings.TrimSpace(params[k])); err == nil && n > 0 {
				return n
			}
		}
		return def
	}
	arg0 := func(k int) int {
		if k < len(params) {
			if n, err := strconv.Atoi(strings.TrimSpace(params[k])); err == nil {
				return n
			}
		}
		return 0
	}
	if private {
		return i + 1 // modes (?25h/l, ?9001h, ...): no layout effect
	}
	switch final {
	case 'A':
		t.cursorUps++
		t.y = max(0, t.y-arg(0, 1))
		t.wrapNext = false
	case 'B', 'e':
		t.y = min(t.rows-1, t.y+arg(0, 1))
		t.wrapNext = false
	case 'C', 'a':
		t.x = min(t.cols-1, t.x+arg(0, 1))
		t.wrapNext = false
	case 'D':
		t.x = max(0, t.x-arg(0, 1))
		t.wrapNext = false
	case 'E':
		t.y = min(t.rows-1, t.y+arg(0, 1))
		t.x, t.wrapNext = 0, false
	case 'F':
		t.y = max(0, t.y-arg(0, 1))
		t.x, t.wrapNext = 0, false
	case 'G', '`':
		t.x = min(t.cols-1, arg(0, 1)-1)
		t.wrapNext = false
	case 'd':
		t.cursorPos++
		t.y = min(t.rows-1, arg(0, 1)-1)
		t.wrapNext = false
	case 'H', 'f':
		t.cursorPos++
		t.y = min(t.rows-1, arg(0, 1)-1)
		t.x = min(t.cols-1, arg(1, 1)-1)
		t.wrapNext = false
	case 'K':
		t.eraseLines++
		row := t.cells[t.y]
		switch arg0(0) {
		case 0:
			fill(row[t.x:])
		case 1:
			fill(row[:t.x+1])
		case 2:
			fill(row)
		}
	case 'J':
		t.eraseDisplay++
		switch arg0(0) {
		case 0:
			fill(t.cells[t.y][t.x:])
			for r := t.y + 1; r < t.rows; r++ {
				fill(t.cells[r])
			}
		case 1:
			for r := 0; r < t.y; r++ {
				fill(t.cells[r])
			}
			fill(t.cells[t.y][:t.x+1])
		case 2, 3:
			for r := range t.cells {
				fill(t.cells[r])
			}
		}
	case 'X':
		n := min(arg(0, 1), t.cols-t.x)
		fill(t.cells[t.y][t.x : t.x+n])
	case 'P':
		n := min(arg(0, 1), t.cols-t.x)
		row := t.cells[t.y]
		copy(row[t.x:], row[t.x+n:])
		fill(row[t.cols-n:])
	case '@':
		n := min(arg(0, 1), t.cols-t.x)
		row := t.cells[t.y]
		copy(row[t.x+n:], row[t.x:])
		fill(row[t.x : t.x+n])
	case 'S':
		t.scrollUp(arg(0, 1))
	case 'L', 'M', 'T', 'r', 'm', 'h', 'l', 'n', 'c', 't', 'q', 's', 'u':
		// SGR, modes, reports, insert/delete line and margins: no layout
		// effect for a dashboard that never uses them.
	}
	return i + 1
}

func fill(r []rune) {
	for i := range r {
		r[i] = ' '
	}
}

// Text is the screen as plain lines, trailing blanks trimmed.
func (t *vt) Text() string {
	lines := make([]string, t.rows)
	for i, row := range t.cells {
		lines[i] = strings.TrimRight(string(row), " ")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}
