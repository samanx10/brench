package tui

import (
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Screen redraws a multi-line frame in place below the cursor, like a
// progress bar that is several lines tall. It never switches to the
// alternate screen, so scrollback stays intact and the final report prints
// right where the dashboard was.
type Screen struct {
	mu     sync.Mutex
	w      io.Writer
	lines  int // terminal rows the frame on screen now takes
	hidden bool
}

// NewScreen draws on w, which must be a terminal with VT processing on.
func NewScreen(w io.Writer) *Screen { return &Screen{w: w} }

// Draw replaces the previous frame with frame (no trailing newline). The
// whole update goes out in one write so the terminal never shows half a frame.
func (s *Screen) Draw(frame string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	if !s.hidden {
		b.WriteString("\x1b[?25l") // hide the cursor while live
		s.hidden = true
	}
	s.rewind(&b)
	// Clear each line's tail as we go: cheaper than a full clear and no flash.
	b.WriteString(strings.ReplaceAll(frame, "\n", "\x1b[K\n"))
	b.WriteString("\x1b[K\x1b[J")
	s.lines = rows(frame, s.cols())
	io.WriteString(s.w, b.String())
}

// rewind moves the cursor to the first column of the current frame's top line.
func (s *Screen) rewind(b *strings.Builder) {
	b.WriteByte('\r')
	if s.lines > 1 {
		b.WriteString("\x1b[" + strconv.Itoa(s.lines-1) + "A")
	}
}

// Clear erases the frame and shows the cursor again, leaving the cursor where
// the frame began. Safe to call more than once.
func (s *Screen) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	if s.lines > 0 {
		s.rewind(&b)
		b.WriteString("\x1b[J")
		s.lines = 0
	}
	if s.hidden {
		b.WriteString("\x1b[?25h")
		s.hidden = false
	}
	if b.Len() > 0 {
		io.WriteString(s.w, b.String())
	}
}

// cols is the terminal width behind the writer, 0 when unknown.
func (s *Screen) cols() int {
	if f, ok := s.w.(*os.File); ok {
		c, _ := Size(f)
		return c
	}
	return 0
}

// rows is how many terminal rows frame occupies at cols columns. A line wider
// than the terminal wraps onto more rows (a window narrower than MinWidth, or
// one shrunk during a run); rewinding by lines alone would then leave copies
// of the frame in scrollback.
func rows(frame string, cols int) int {
	n := 0
	for _, line := range strings.Split(frame, "\n") {
		if v := visible(line); cols > 0 && v > cols {
			n += (v + cols - 1) / cols
		} else {
			n++
		}
	}
	return n
}
