//go:build !windows

package main

import (
	"errors"
	"time"
)

// runPTY is Windows only. On unix capture with util-linux script and replay:
//
//	script -qfec 'stty cols 80 rows 32; brench run ... --live' cap.typescript
//	ttycheck analyze -cols 80 cap.typescript
func runPTY(cmd []string, cols, rows int, stopAfter, timeout time.Duration) (capture, error) {
	return capture{}, errors.New("run needs a Windows ConPTY; on unix capture with `script` and use analyze")
}
