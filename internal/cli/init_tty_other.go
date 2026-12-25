//go:build !windows

package cli

import "os"

// fileIsConsole reports whether f is a terminal (a character device that is
// not /dev/null).
func fileIsConsole(f *os.File) bool {
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}
