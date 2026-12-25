package loadtest

import (
	"net"
	"syscall"
	"unsafe"
)

var procWSAPoll = syscall.NewLazyDLL("ws2_32.dll").NewProc("WSAPoll")

// wsaPollFD is WSAPOLLFD.
type wsaPollFD struct {
	fd      uintptr
	events  int16
	revents int16
}

const pollRdNorm = 0x0100 // POLLRDNORM

// connGone reports whether an idle connection is readable: the server
// closed it (FIN or reset) or sent bytes nobody asked for. Either way
// net/http's background reader would have dropped it already. One WSAPoll
// with a zero timeout; false when it cannot tell.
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
		pfd := wsaPollFD{fd: fd, events: pollRdNorm}
		n, _, _ := procWSAPoll.Call(uintptr(unsafe.Pointer(&pfd)), 1, 0)
		gone = int32(n) > 0 && pfd.revents != 0
	})
	return gone
}
