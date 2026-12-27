// Package tui draws brench's live terminal dashboards (`brench run --live`,
// `brench vs`, `brench llm`) with ANSI escapes only: no dependencies beyond
// the standard library.
//
// Every renderer is a pure function of a frame struct and Options (width,
// colour), so frames are tested as golden text files. Screen does the
// in-place redraw; Detect decides whether a stream can host a dashboard.
package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Options control one rendered frame.
type Options struct {
	Width  int  // terminal columns; clamped to [MinWidth, MaxWidth]
	Height int  // terminal rows; 0 = unlimited. Frames never exceed Height-1 lines
	Color  bool // emit ANSI SGR colours
}

const (
	MinWidth     = 60
	MaxWidth     = 120
	DefaultWidth = 80
)

func (o Options) width() int {
	w := o.Width
	if w <= 0 {
		w = DefaultWidth
	}
	return min(max(w, MinWidth), MaxWidth)
}

// pen wraps text in SGR codes when colour is on. Width maths always uses the
// visible text (see visible), so colours never break alignment.
type pen struct{ on bool }

func (p pen) wrap(code, t string) string {
	if !p.on || t == "" {
		return t
	}
	return "\x1b[" + code + "m" + t + "\x1b[0m"
}

func (p pen) bold(t string) string    { return p.wrap("1", t) }
func (p pen) dim(t string) string     { return p.wrap("2", t) }
func (p pen) red(t string) string     { return p.wrap("31", t) }
func (p pen) yellow(t string) string  { return p.wrap("33", t) }
func (p pen) blue(t string) string    { return p.wrap("94", t) } // bright: plain 34 is about 2.6:1 on a dark terminal
func (p pen) magenta(t string) string { return p.wrap("35", t) }
func (p pen) cyan(t string) string    { return p.wrap("36", t) }
func (p pen) brand(t string) string   { return p.wrap("1;36", t) }
func (p pen) label(t string) string   { return p.wrap("2", t) }

// warn draws a "▲ ..." warning line: the triangle in yellow, the words bold
// in the terminal's own colour. Yellow text is hard to read on a light
// background (about 2:1 in common light themes); the default colour reads
// on any theme.
func (p pen) warn(t string) string {
	if rest, ok := strings.CutPrefix(t, "▲ "); ok && p.on {
		return p.yellow("▲") + " " + p.bold(rest)
	}
	return p.yellow(t)
}

// visible is the number of terminal columns s takes, ignoring SGR escapes.
// Every glyph brench draws (blocks, braille, box drawing) is one column wide.
func visible(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if j := OSCEnd(s, i); j > i {
			i = j
			continue
		}
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			i = j + 1
			continue
		}
		_, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		n++
	}
	return n
}

// OSCEnd returns the index just past an OSC escape (ESC ] ... ended by BEL
// or ESC \, such as an OSC 8 hyperlink) that starts at s[i], or i when
// none starts there. An OSC takes no columns.
func OSCEnd(s string, i int) int {
	if i+1 >= len(s) || s[i] != 0x1b || s[i+1] != ']' {
		return i
	}
	for j := i + 2; j < len(s); j++ {
		switch {
		case s[j] == 0x07:
			return j + 1
		case s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\':
			return j + 2
		}
	}
	return len(s)
}

// StripANSI removes SGR and OSC escapes (used by tests and the plain fallback).
func StripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if j := OSCEnd(s, i); j > i {
			i = j
			continue
		}
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			i = j + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func padR(s string, n int) string {
	if w := visible(s); w < n {
		return s + strings.Repeat(" ", n-w)
	}
	return s
}

func padL(s string, n int) string {
	if w := visible(s); w < n {
		return strings.Repeat(" ", n-w) + s
	}
	return s
}

// truncate cuts plain text to n columns, ending with … when it had to cut.
func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// spread puts left and right on one line of width w, right-aligned.
func spread(left, right string, w int) string {
	gap := w - visible(left) - visible(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

// ---- number formatting (same conventions as the cli report) ----

func fmtInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// fmtRate prints a rate: one decimal below 1,000, whole numbers above.
func fmtRate(v float64) string {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return "-"
	case v >= 1000:
		return fmtInt(int64(math.Round(v)))
	default:
		return strconv.FormatFloat(v, 'f', 1, 64)
	}
}

// fmtMs prints milliseconds with 3 significant digits (HDR precision).
func fmtMs(v float64) string {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return "-"
	case v <= 0:
		return "-"
	case v < 1:
		return fmt.Sprintf("%.3f ms", v)
	case v < 10:
		return fmt.Sprintf("%.2f ms", v)
	case v < 100:
		return fmt.Sprintf("%.1f ms", v)
	case v < 1000:
		return fmt.Sprintf("%.0f ms", v)
	case v < 10000:
		return fmt.Sprintf("%.2f s", v/1000)
	default:
		return fmt.Sprintf("%.1f s", v/1000)
	}
}

// fmtClock prints seconds as 9s, 1m05s.
func fmtClock(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	s := int(math.Floor(sec + 1e-9))
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}
