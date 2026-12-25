//go:build windows

package cli

import (
	"os"
	"syscall"
)

// fileIsConsole reports whether f is an interactive console. NUL is a
// character device on Windows too, so the mode bits alone would call it a
// terminal; only a real console answers GetConsoleMode.
func fileIsConsole(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}
