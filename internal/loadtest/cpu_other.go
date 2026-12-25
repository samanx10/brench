//go:build !windows && !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package loadtest

import "time"

// processCPU is not measured on this platform.
func processCPU() (time.Duration, bool) { return 0, false }
