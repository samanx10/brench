package tui

import (
	"io"
	"os"
	"strconv"
)

// Caps describes what a stream can do.
type Caps struct {
	TTY   bool // a terminal that can be redrawn in place
	Color bool // ANSI colours allowed
	Width int  // columns, 0 when unknown
	// Height is the number of rows, 0 when unknown.
	Height int
}

// Detect reports the capabilities of w. getenv is os.Getenv in production.
// A dashboard needs a terminal that is not TERM=dumb; colour additionally
// honours NO_COLOR. On Windows, Detect turns on VT processing for the
// console (Windows Terminal has it on already; the classic console does not)
// and reports no TTY if that fails.
func Detect(w io.Writer, getenv func(string) string) Caps {
	f, ok := File(w)
	if !ok || !isCharDevice(f) || getenv("TERM") == "dumb" {
		return Caps{}
	}
	if !enableVT(f) {
		return Caps{}
	}
	c := Caps{TTY: true, Color: getenv("NO_COLOR") == ""}
	c.Width, c.Height = Size(f)
	if c.Width == 0 {
		if n, err := strconv.Atoi(getenv("COLUMNS")); err == nil && n > 0 {
			c.Width = n
		}
	}
	return c
}

func isCharDevice(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// File returns the *os.File behind w: w itself, or the writer a wrapper
// (anything with Unwrap() io.Writer, such as brench's word-wrapping stderr)
// passes its output to.
func File(w io.Writer) (*os.File, bool) {
	for range 4 {
		switch v := w.(type) {
		case *os.File:
			return v, true
		case interface{ Unwrap() io.Writer }:
			w = v.Unwrap()
		default:
			return nil, false
		}
	}
	return nil, false
}
