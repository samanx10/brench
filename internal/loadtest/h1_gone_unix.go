//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package loadtest

import (
	"errors"
	"net"
	"syscall"
)

// connGone reports whether an idle connection is readable: the server
// closed it (FIN or reset) or sent bytes nobody asked for. Either way
// net/http's background reader would have dropped it already. One
// non-blocking peek; false when it cannot tell.
func connGone(c net.Conn) bool {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return false
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return false
	}
	gone := false
	_ = rc.Control(func(fd uintptr) {
		var b [1]byte
		_, _, err := syscall.Recvfrom(int(fd), b[:], syscall.MSG_PEEK|syscall.MSG_DONTWAIT)
		switch {
		case err == nil:
			gone = true // unsolicited bytes, or 0 bytes: EOF
		case errors.Is(err, syscall.EAGAIN), errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EINTR):
		default:
			gone = true // reset or another socket error
		}
	})
	return gone
}
