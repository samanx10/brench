package loadtest

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The proxy guard: the private-address rule for runs through a proxy.
//
// Without a proxy, the dialer's Control hook checks every address brench
// connects to. Through a proxy the dialer only connects to the proxy, and
// the proxy resolves and dials the target itself: a name that resolves to a
// private address at the proxy (an internal name, split-horizon DNS, DNS
// rebinding between brench's check and the proxy's lookup) would be reached
// without --allow-private. So when private targets are blocked, brench
// never hands the proxy a host name:
//
//   - It resolves the target here, refuses it when any address is private
//     (also after --connect-to/--resolve), and pins host:port to one checked
//     address, IPv4 first. The pin lasts pinTTL; then the name is resolved
//     again and every address checked again, so a name that moves to a
//     private address (DNS rebinding) is refused from then on, and a name
//     that moves to another public address is followed. A tunnel the proxy
//     could not open to the pinned address moves the pin to the next
//     checked address of the same answer; when every one failed, the next
//     connection resolves again. If a re-resolution fails (DNS down), the
//     old checked addresses stay in use for pinRetry and the lookup is
//     tried again.
//   - https:// targets through an http(s) proxy: brench opens the tunnel
//     itself (CONNECT ip:port), then does TLS through it with the URL's
//     host as the server name, so certificates are checked as usual.
//   - http:// targets through an http(s) proxy: the request goes to the
//     proxy with the IP in the request line (GET http://ip:port/path) and
//     the original Host header.
//   - socks5:// (and socks5h://): brench speaks SOCKS5 and asks for the IP.
//
// The proxy itself is dialled through the guarded dialer, so a private or
// loopback proxy is refused as before. A name that does not resolve on this
// machine fails as a DNS error instead of being left to the proxy.
// "env" proxies are not guarded (CLI only).

// proxyGuard routes a run's HTTP traffic through proxy with pinned target
// addresses.
type proxyGuard struct {
	proxy     *url.URL
	proxyAddr string   // host:port dialled for the proxy
	dial      dialFunc // guarded, paced dialer (connects to the proxy only)
	connectTo map[string]string
	tlsCfg    *tls.Config // for an https:// proxy
	policy    addrPolicy  // which target addresses the proxy may be handed
	lookup    func(ctx context.Context, host string) ([]net.IPAddr, error)

	now  func() time.Time // a test hook
	mu   sync.Mutex
	pins map[string]*pinned // "host:port" as in the URL, lower case
}

// pinTTL is how long a pinned address is used before the name is resolved
// (and checked) again; pinRetry is how long old addresses stay in use when
// that lookup fails.
const (
	pinTTL   = 30 * time.Second
	pinRetry = 5 * time.Second
)

// pinned is a target's checked addresses ("ip:port", IPv4 first) and the
// one in use.
type pinned struct {
	addrs   []string
	cur     int
	expires time.Time // zero: never (an IP literal)
	failed  int       // tunnels in a row that failed since the last lookup
}

// proxyLookup resolves target names for the proxy guard (a test hook).
var proxyLookup = net.DefaultResolver.LookupIPAddr

func newProxyGuard(proxy *url.URL, dial dialFunc, connectTo map[string]string, tlsCfg *tls.Config, p addrPolicy) *proxyGuard {
	ct := make(map[string]string, len(connectTo))
	for from, to := range connectTo {
		ct[strings.ToLower(from)] = to
	}
	return &proxyGuard{proxy: proxy, proxyAddr: proxyHostPort(proxy), dial: dial, connectTo: ct, tlsCfg: tlsCfg, policy: p,
		lookup: proxyLookup, now: time.Now, pins: map[string]*pinned{}}
}

func (g *proxyGuard) socks() bool { return strings.HasPrefix(g.proxy.Scheme, "socks5") }

// proxyHostPort is u's host:port with the scheme's default port.
func proxyHostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// pin returns the checked "ip:port" for a target "host:port" (connectTo
// applied first). Every address the name has must be public, at every
// lookup.
func (g *proxyGuard) pin(ctx context.Context, hostport string) (string, error) {
	key := strings.ToLower(hostport)
	now := g.now()
	g.mu.Lock()
	p := g.pins[key]
	if p != nil && (p.expires.IsZero() || now.Before(p.expires)) {
		a := p.addrs[p.cur]
		g.mu.Unlock()
		return a, nil
	}
	if p != nil {
		// One caller looks the name up again; the others keep the checked
		// address meanwhile instead of all resolving at once.
		p.expires = now.Add(pinRetry)
	}
	g.mu.Unlock()
	addrs, literal, err := g.resolve(ctx, key)
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		var dnsErr *net.DNSError
		if p != nil && errors.As(err, &dnsErr) && dnsErr.IsTemporary {
			p.expires = now.Add(pinRetry) // DNS trouble: keep the checked addresses a little
			return p.addrs[p.cur], nil
		}
		delete(g.pins, key) // private now, or gone: never reuse the old answer
		return "", err
	}
	np := &pinned{addrs: addrs}
	if !literal {
		np.expires = now.Add(pinTTL)
	}
	if p != nil { // stay on the address in use if the new answer still has it
		for i, a := range addrs {
			if a == p.addrs[p.cur] {
				np.cur = i
			}
		}
	}
	g.pins[key] = np
	return np.addrs[np.cur], nil
}

// resolve looks up key's host (after connectTo) and checks every address.
// literal: the target is an IP, nothing to look up again.
func (g *proxyGuard) resolve(ctx context.Context, key string) (addrs []string, literal bool, err error) {
	to := key
	if m, ok := g.connectTo[key]; ok {
		to = m
	}
	host, port, err := net.SplitHostPort(to)
	if err != nil {
		return nil, false, err
	}
	if localName(host) {
		// a proxy resolves "localhost" itself (its own loopback, not ours)
		return nil, false, errPrivateAddress
	}
	if ip := net.ParseIP(host); ip != nil {
		if g.policy.blockedIP(ip) {
			return nil, false, errPrivateAddress
		}
		return []string{net.JoinHostPort(ip.String(), port)}, true, nil
	}
	ips, err := g.lookup(ctx, host)
	if err != nil {
		return nil, false, err
	}
	if len(ips) == 0 {
		return nil, false, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	for _, a := range ips {
		if g.policy.blockedIP(a.IP) {
			return nil, false, errPrivateAddress
		}
	}
	// IPv4 first, like most proxies' own lookups, then IPv6; each once.
	seen := make(map[string]bool, len(ips))
	for _, v4 := range []bool{true, false} {
		for _, a := range ips {
			if (a.IP.To4() != nil) != v4 {
				continue
			}
			hp := net.JoinHostPort(a.IP.String(), port)
			if !seen[hp] {
				seen[hp] = true
				addrs = append(addrs, hp)
			}
		}
	}
	return addrs, false, nil
}

// unreachable records that the proxy could not open a tunnel to addr for
// hostport: the pin moves to the next checked address of the answer, and
// once each has failed the next connection resolves again.
func (g *proxyGuard) unreachable(hostport, addr string) {
	key := strings.ToLower(hostport)
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.pins[key]
	if p == nil || p.addrs[p.cur] != addr {
		return // already moved on
	}
	p.failed++
	if p.failed >= len(p.addrs) {
		if !p.expires.IsZero() {
			p.expires = g.now() // expired: resolve at the next dial
		}
		p.failed = 0
		return
	}
	p.cur = (p.cur + 1) % len(p.addrs)
}

// proxyFor is the transport's Proxy func: only http:// targets through an
// http(s) proxy use net/http's forward proxying; every other request is a
// "direct" dial that dialContext turns into a tunnel.
func (g *proxyGuard) proxyFor(r *http.Request) (*url.URL, error) {
	if !g.socks() && r.URL.Scheme == "http" {
		return g.proxy, nil
	}
	return nil, nil
}

// dialContext dials the proxy for net/http's forward requests and opens a
// pinned tunnel for everything else. An https target whose host:port is the
// proxy's own is dialled directly: it is a public, checked address either
// way.
func (g *proxyGuard) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if !g.socks() && strings.EqualFold(addr, g.proxyAddr) {
		return g.dial(ctx, network, addr)
	}
	target, err := g.pin(ctx, addr)
	if err != nil {
		return nil, err
	}
	conn, err := g.dialProxy(ctx, network)
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	tunnel := conn
	if g.socks() {
		err = g.socksConnect(conn, target)
	} else {
		tunnel, err = g.httpConnect(conn, target) // nil on error: close conn itself
	}
	if err != nil {
		conn.Close()
		var refused *tunnelRefused
		if errors.As(err, &refused) {
			g.unreachable(addr, target)
		}
		return nil, err
	}
	_ = tunnel.SetDeadline(time.Time{})
	return tunnel, nil
}

// dialProxy connects to the proxy (TLS for an https:// proxy).
func (g *proxyGuard) dialProxy(ctx context.Context, network string) (net.Conn, error) {
	conn, err := g.dial(ctx, network, g.proxyAddr)
	if err != nil {
		return nil, err
	}
	if g.proxy.Scheme != "https" {
		return conn, nil
	}
	cfg := &tls.Config{}
	if g.tlsCfg != nil {
		cfg = g.tlsCfg.Clone()
	}
	cfg.ServerName, cfg.NextProtos = g.proxy.Hostname(), nil
	tc := tls.Client(conn, cfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return tc, nil
}

func (g *proxyGuard) basicAuth() string {
	if g.proxy.User == nil {
		return ""
	}
	pw, _ := g.proxy.User.Password()
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(g.proxy.User.Username()+":"+pw))
}

// httpConnect asks an HTTP proxy for a tunnel to target (an ip:port).
func (g *proxyGuard) httpConnect(conn net.Conn, target string) (net.Conn, error) {
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: http.Header{}}
	if a := g.basicAuth(); a != "" {
		req.Header.Set("Proxy-Authorization", a)
	}
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, &tunnelRefused{fmt.Sprintf("proxy refused the tunnel: %s", resp.Status)}
	}
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

// tunnelRefused: the proxy answered but could not reach the target address
// (CONNECT not 2xx, a SOCKS5 failure code).
type tunnelRefused struct{ msg string }

func (e *tunnelRefused) Error() string { return e.msg }

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// socksConnect does a SOCKS5 CONNECT (RFC 1928, user/password RFC 1929) to
// target, an ip:port, so the proxy never resolves a name.
func (g *proxyGuard) socksConnect(conn net.Conn, target string) error {
	host, portS, err := net.SplitHostPort(target)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portS)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	user, pass := "", ""
	if g.proxy.User != nil {
		user = g.proxy.User.Username()
		pass, _ = g.proxy.User.Password()
	}
	methods := []byte{0x00}
	if user != "" {
		methods = []byte{0x00, 0x02}
	}
	if _, err := conn.Write(append([]byte{5, byte(len(methods))}, methods...)); err != nil {
		return err
	}
	var b [2]byte
	if _, err := io.ReadFull(conn, b[:]); err != nil {
		return err
	}
	switch {
	case b[0] != 5:
		return errors.New("socks5 proxy: unexpected reply")
	case b[1] == 0x02 && user != "":
		if len(user) > 255 || len(pass) > 255 {
			return errors.New("socks5 proxy: user or password too long")
		}
		msg := append([]byte{1, byte(len(user))}, user...)
		msg = append(append(msg, byte(len(pass))), pass...)
		if _, err := conn.Write(msg); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, b[:]); err != nil {
			return err
		}
		if b[1] != 0 {
			return errors.New("socks5 proxy: authentication failed")
		}
	case b[1] != 0x00:
		return errors.New("socks5 proxy: no acceptable authentication method")
	}
	req := []byte{5, 1, 0}
	if ip4 := ip.To4(); ip4 != nil {
		req = append(append(req, 1), ip4...)
	} else {
		req = append(append(req, 4), ip.To16()...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	if _, err := conn.Write(req); err != nil {
		return err
	}
	var h [4]byte
	if _, err := io.ReadFull(conn, h[:]); err != nil {
		return err
	}
	if h[1] != 0 {
		return &tunnelRefused{fmt.Sprintf("socks5 proxy refused the connection (code %d)", h[1])}
	}
	var skip int
	switch h[3] {
	case 1:
		skip = 4
	case 4:
		skip = 16
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return err
		}
		skip = int(l[0])
	default:
		return errors.New("socks5 proxy: bad reply address")
	}
	_, err = io.ReadFull(conn, make([]byte, skip+2))
	return err
}

// guardedRoundTripper sends http:// requests to the proxy with the pinned
// IP in the request line and the original Host header. Responses keep the
// caller's request, so redirects and cookies see the real host.
type guardedRoundTripper struct {
	g    *proxyGuard
	next http.RoundTripper
}

func (rt *guardedRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if rt.g.socks() || req.URL.Scheme != "http" {
		return rt.next.RoundTrip(req)
	}
	port := req.URL.Port()
	if port == "" {
		port = "80"
	}
	pinned, err := rt.g.pin(req.Context(), net.JoinHostPort(req.URL.Hostname(), port))
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	r2 := req.Clone(req.Context())
	if r2.Host == "" {
		r2.Host = req.URL.Host
	}
	r2.URL.Host = pinned
	// net/http writes a proxied request line from the Host header, so the
	// absolute IP form goes in Opaque ("//ip:port/path" is sent as
	// "http://ip:port/path"); the Host header keeps the name.
	r2.URL.Opaque = "//" + pinned + req.URL.EscapedPath()
	resp, err := rt.next.RoundTrip(r2)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}

// CloseIdleConnections passes through (http.Client.CloseIdleConnections).
func (rt *guardedRoundTripper) CloseIdleConnections() {
	if c, ok := rt.next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}
