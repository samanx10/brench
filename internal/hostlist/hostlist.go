// Package hostlist matches hosts against an operator's allowlist: the
// --env-hosts list of brench serve and brench mcp, the only hosts a request
// carrying a ${env:NAME} value may go to.
//
// An entry is an exact host (api.example.com, 203.0.113.7, ::1), a host and
// port (api.example.com:8443, [::1]:8080), or *.domain, which matches every
// subdomain of domain but not domain itself (list both for both). Names are
// compared case-insensitively after IDNA (punycode) conversion and without
// a trailing dot; IP addresses in their canonical form. An entry without a
// port matches any port.
package hostlist

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

type entry struct {
	host string // normalised name or IP; for a wildcard, the parent domain
	port string // "" = any port
	wild bool   // *.domain: subdomains of host only
}

// List is a parsed allowlist. The zero value and nil allow nothing.
type List struct {
	entries []entry
}

// Parse reads a comma-separated list of entries. Empty items are skipped;
// a malformed entry is an error naming it.
func Parse(list string) (*List, error) {
	l := &List{}
	seen := map[entry]bool{}
	for _, raw := range strings.Split(list, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		e, err := parseEntry(raw)
		if err != nil {
			return nil, err
		}
		if !seen[e] {
			seen[e] = true
			l.entries = append(l.entries, e)
		}
	}
	return l, nil
}

// MustParse is Parse for lists known to be valid (tests, constants).
func MustParse(list string) *List {
	l, err := Parse(list)
	if err != nil {
		panic(err)
	}
	return l
}

func parseEntry(raw string) (entry, error) {
	bad := func(why string) (entry, error) {
		return entry{}, fmt.Errorf("%q: %s (write a host, host:port or *.domain, for example api.example.com,*.example.com,127.0.0.1:8080)", raw, why)
	}
	if strings.Contains(raw, "://") || strings.ContainsAny(raw, "/@?# ") {
		return bad("not a host")
	}
	s := raw
	var e entry
	if strings.HasPrefix(s, "*.") {
		e.wild = true
		s = s[2:]
	}
	if strings.Contains(s, "*") {
		return bad("* is only allowed as the first label, *.domain")
	}
	host := s
	switch {
	case strings.HasPrefix(s, "["):
		h, p, err := net.SplitHostPort(s)
		if err != nil {
			if !strings.HasSuffix(s, "]") {
				return bad("a bracketed IPv6 address is written [::1] or [::1]:8080")
			}
			h = s[1 : len(s)-1]
		}
		if err == nil && p == "" {
			return bad("the port must be 1-65535")
		}
		host, e.port = h, p
		if net.ParseIP(host) == nil {
			return bad("only an IPv6 address goes in brackets")
		}
	case strings.Count(s, ":") == 1:
		h, p, err := net.SplitHostPort(s)
		if err != nil {
			return bad("not host:port")
		}
		if p == "" {
			return bad("the port must be 1-65535")
		}
		host, e.port = h, p
	}
	if e.port != "" {
		if n, err := strconv.Atoi(e.port); err != nil || n < 1 || n > 65535 {
			return bad("the port must be 1-65535")
		}
		e.port = strconv.Itoa(mustAtoi(e.port))
	}
	h, ok := Normalize(host)
	if !ok || h == "" {
		return bad("not a valid host name or IP address")
	}
	if e.wild && net.ParseIP(h) != nil {
		return bad("*. goes before a domain name, not an IP address")
	}
	e.host = h
	return e, nil
}

func mustAtoi(s string) int { n, _ := strconv.Atoi(s); return n }

// Normalize returns the form hosts are compared in: an IP address in its
// canonical form (an IPv4-mapped IPv6 address as IPv4), a name lower-case,
// in punycode and without a trailing dot. ok is false for a name IDNA
// refuses.
func Normalize(host string) (string, bool) {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if ip := net.ParseIP(host); ip != nil {
		return ip.String(), true
	}
	host = strings.TrimSuffix(host, ".")
	if isASCII(host) {
		// as net/http: an ASCII name is used as written (punycode stays
		// punycode), only its case does not matter
		return strings.ToLower(host), true
	}
	a, err := idna.Lookup.ToASCII(host)
	if err != nil {
		return "", false
	}
	return strings.ToLower(a), true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Len is the number of entries.
func (l *List) Len() int {
	if l == nil {
		return 0
	}
	return len(l.entries)
}

// Strings returns the entries in their normalised form, in the order given.
func (l *List) Strings() []string {
	if l == nil {
		return nil
	}
	out := make([]string, 0, len(l.entries))
	for _, e := range l.entries {
		h := e.host
		if e.wild {
			h = "*." + h
		}
		if e.port != "" {
			h = net.JoinHostPort(h, e.port)
		} else if strings.Contains(h, ":") {
			h = "[" + h + "]"
		}
		out = append(out, h)
	}
	return out
}

// String is the list as Parse reads it.
func (l *List) String() string { return strings.Join(l.Strings(), ",") }

// Allows reports whether host (a name or IP, IPv6 with or without
// brackets) on port (decimal; "" when unknown) is listed. An entry with a
// port needs that port.
func (l *List) Allows(host, port string) bool {
	if l == nil {
		return false
	}
	h, ok := Normalize(host)
	if !ok || h == "" {
		return false
	}
	if n, err := strconv.Atoi(port); err == nil {
		port = strconv.Itoa(n) // :080 is port 80
	}
	isIP := net.ParseIP(h) != nil
	for _, e := range l.entries {
		if e.port != "" && e.port != port {
			continue
		}
		if e.wild {
			if !isIP && strings.HasSuffix(h, "."+e.host) {
				return true
			}
			continue
		}
		if h == e.host {
			return true
		}
	}
	return false
}

// DefaultPort is the port a URL with scheme uses when it names none: 80
// for http and ws, 443 for https and wss, 1080 for socks5; "" otherwise.
func DefaultPort(scheme string) string {
	switch strings.ToLower(scheme) {
	case "http", "ws":
		return "80"
	case "https", "wss":
		return "443"
	case "socks5", "socks5h":
		return "1080"
	}
	return ""
}

// AllowsURL reports whether u's host and port (or its scheme's default
// port) are listed.
func (l *List) AllowsURL(u *url.URL) bool {
	port := u.Port()
	if port == "" {
		port = DefaultPort(u.Scheme)
	}
	return l.Allows(u.Hostname(), port)
}

// HostPort is host and port as shown in messages: host:port, [v6]:port,
// or the host alone when port is "".
func HostPort(host, port string) string {
	if h, ok := Normalize(host); ok && h != "" {
		host = h
	}
	if port == "" {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	return net.JoinHostPort(host, port)
}
