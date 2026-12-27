//go:build !windows && !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package tui

import (
	"errors"
	"os"
)

func rawKeys(*os.File) (func(), error) {
	return nil, errors.New("key input is not supported on this platform")
}
