//go:build !windows && !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package loadtest

import "net"

// connGone cannot poll the socket here: a stale connection is then found
// when the request fails, as before.
func connGone(net.Conn) bool { return false }
