//go:build !windows && !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package tui

import "os"

func enableVT(*os.File) bool { return true }

// Size is unknown on this platform.
func Size(*os.File) (cols, rows int) { return 0, 0 }
