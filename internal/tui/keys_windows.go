//go:build windows

package tui

import (
	"errors"
	"os"
	"syscall"
)

// Console input modes (wincon.h).
const (
	enableLineInput = 0x0002
	enableEchoInput = 0x0004
)

func rawKeys(f *os.File) (func(), error) {
	h := syscall.Handle(f.Fd())
	var mode uint32
	if err := syscall.GetConsoleMode(h, &mode); err != nil {
		return nil, errors.New("not a console")
	}
	// ENABLE_PROCESSED_INPUT stays on: Ctrl-C is still a signal.
	raw := mode &^ (enableLineInput | enableEchoInput)
	if r, _, err := procSetConsoleMode.Call(uintptr(h), uintptr(raw)); r == 0 {
		return nil, err
	}
	return func() { procSetConsoleMode.Call(uintptr(h), uintptr(mode)) }, nil
}
