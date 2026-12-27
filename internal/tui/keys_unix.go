//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package tui

import (
	"os"
	"syscall"
	"unsafe"
)

func termios(fd uintptr, req uint, t *syscall.Termios) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(req), uintptr(unsafe.Pointer(t))); errno != 0 {
		return errno
	}
	return nil
}

func rawKeys(f *os.File) (func(), error) {
	fd := f.Fd()
	var old syscall.Termios
	if err := termios(fd, ioctlGetTermios, &old); err != nil {
		return nil, err
	}
	raw := old
	// No line editing and no echo; ISIG stays, so Ctrl-C is still SIGINT.
	raw.Lflag &^= syscall.ICANON | syscall.ECHO
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if err := termios(fd, ioctlSetTermios, &raw); err != nil {
		return nil, err
	}
	return func() { termios(fd, ioctlSetTermios, &old) }, nil
}
