package tui

import "os"

// RawKeys puts the terminal behind f (stdin) into a mode where each key
// press can be read as it is typed, without echo: "cbreak", not fully raw,
// so Ctrl-C still sends an interrupt and output is unchanged. It returns a
// function that restores the previous mode; call it on every way out. It
// fails when f is not a terminal.
func RawKeys(f *os.File) (restore func(), err error) { return rawKeys(f) }
