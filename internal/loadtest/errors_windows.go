//go:build windows

package loadtest

import (
	"errors"
	"syscall"
)

// Winsock reports refused and reset connections with its own error numbers
// (WSAECONNREFUSED 10061, WSAECONNRESET 10054, WSAECONNABORTED 10053), which
// are not equal to syscall.ECONNREFUSED/ECONNRESET on Windows.
const (
	wsaeConnAborted syscall.Errno = 10053
	wsaeConnReset   syscall.Errno = 10054
	wsaeConnRefused syscall.Errno = 10061
)

func isConnRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, wsaeConnRefused)
}

func isConnReset(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, wsaeConnReset) || errors.Is(err, wsaeConnAborted)
}
