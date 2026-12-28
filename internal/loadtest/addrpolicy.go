package loadtest

import (
	"net"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// addrPolicy is which non-public addresses a run may reach.
//
//   - private (--allow-private): every address, the guard is off.
//   - loopback (--allow-loopback): this machine only, 127.0.0.0/8, ::1 and
//     localhost names; every other private, link-local, shared or
//     unspecified address (0.0.0.0, ::) stays blocked, and so does a name
//     that resolves to one.
//   - neither: public addresses only (the default).
type addrPolicy struct{ private, loopback bool }

func policyOf(l models.Limits) addrPolicy {
	return addrPolicy{private: l.AllowPrivate, loopback: l.AllowLoopback}
}

// open: the guard is off (every address allowed).
func (p addrPolicy) open() bool { return p.private }

// blockedIP reports whether the guard refuses a connection to ip.
func (p addrPolicy) blockedIP(ip net.IP) bool {
	if p.private || !isPrivateIP(ip) {
		return false
	}
	return !p.loopback || !ip.IsLoopback()
}

// localName: localhost or a name under .localhost (RFC 6761 loopback names).
func localName(host string) bool {
	l := strings.ToLower(strings.TrimSuffix(host, "."))
	return l == "localhost" || strings.HasSuffix(l, ".localhost")
}

// blockedLiteral checks what can be decided without DNS: a literal IP or a
// localhost name. Other names return false (the DNS check and the dialer
// decide those).
func (p addrPolicy) blockedLiteral(host string) bool {
	if p.private {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return p.blockedIP(ip)
	}
	if localName(host) {
		return !p.loopback
	}
	return false
}

// literal: host is an IP or a localhost name, so no lookup is needed.
func literal(host string) bool { return net.ParseIP(host) != nil || localName(host) }

// BlockedIP reports whether a run with these limits refuses to connect to ip
// (--allow-private allows all, --allow-loopback this machine only).
func BlockedIP(ip net.IP, l models.Limits) bool { return policyOf(l).blockedIP(ip) }
