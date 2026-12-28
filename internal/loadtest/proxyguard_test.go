package loadtest

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeProxy is an HTTP proxy (CONNECT and forward requests) or a SOCKS5
// proxy that records what it was asked for and sends every tunnel to
// backend, whatever address the client named: like a proxy on a network
// where that address leads somewhere.
type fakeProxy struct {
	ln      net.Listener
	backend string
	mu      sync.Mutex
	asked   []string // CONNECT authority, forward request-line host, or SOCKS5 address
	hosts   []string // Host header of forward requests
	auth    []string
	refuse  string // a CONNECT authority answered 502
}

func (p *fakeProxy) record(asked, host, auth string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, asked)
	if host != "" {
		p.hosts = append(p.hosts, host)
	}
	if auth != "" {
		p.auth = append(p.auth, auth)
	}
}

func (p *fakeProxy) setRefuse(authority string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refuse = authority
}

func (p *fakeProxy) seen() (asked, hosts, auth []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.asked...), append([]string(nil), p.hosts...), append([]string(nil), p.auth...)
}

func startFakeProxy(t *testing.T, socks bool, backend string) *fakeProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProxy{ln: ln, backend: backend}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if socks {
				go p.serveSOCKS(c)
			} else {
				go p.serveHTTP(c)
			}
		}
	}()
	return p
}

func (p *fakeProxy) splice(c net.Conn, br io.Reader) {
	b, err := net.Dial("tcp", p.backend)
	if err != nil {
		c.Close()
		return
	}
	go func() { _, _ = io.Copy(b, br); b.Close() }()
	_, _ = io.Copy(c, b)
	c.Close()
}

// serveHTTP reads requests by hand: http.ReadRequest would replace the
// Host header with the request line's host, which is what is under test.
func (p *fakeProxy) serveHTTP(c net.Conn) {
	br := bufio.NewReader(c)
	tp := textproto.NewReader(br)
	for {
		line, err := tp.ReadLine()
		if err != nil {
			c.Close()
			return
		}
		h, err := tp.ReadMIMEHeader()
		if err != nil {
			c.Close()
			return
		}
		f := strings.Fields(line) // METHOD URI VERSION
		if len(f) != 3 {
			c.Close()
			return
		}
		if f[0] == http.MethodConnect {
			p.record(f[1], "", h.Get("Proxy-Authorization"))
			p.mu.Lock()
			refuse := p.refuse
			p.mu.Unlock()
			if f[1] == refuse {
				_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
				c.Close()
				return
			}
			_, _ = io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			p.splice(c, br)
			return
		}
		u, _ := url.Parse(f[1])
		p.record(u.Host, h.Get("Host")+" "+u.RequestURI(), h.Get("Proxy-Authorization"))
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 3\r\n\r\nfwd")
	}
}

func (p *fakeProxy) serveSOCKS(c net.Conn) {
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		c.Close()
		return
	}
	_, _ = io.ReadFull(c, make([]byte, hdr[1]))
	_, _ = c.Write([]byte{5, 0})
	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil {
		c.Close()
		return
	}
	var asked string
	switch req[3] {
	case 1, 4:
		n := 4
		if req[3] == 4 {
			n = 16
		}
		ip := make([]byte, n)
		_, _ = io.ReadFull(c, ip)
		asked = net.IP(ip).String()
	case 3:
		var l [1]byte
		_, _ = io.ReadFull(c, l[:])
		name := make([]byte, l[0])
		_, _ = io.ReadFull(c, name)
		asked = "name:" + string(name)
	}
	var port [2]byte
	_, _ = io.ReadFull(c, port[:])
	p.record(net.JoinHostPort(asked, strconv.Itoa(int(binary.BigEndian.Uint16(port[:])))), "", "")
	_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	p.splice(c, c)
}

// fakeDNS makes the guard's lookups answer from table.
func fakeDNS(t *testing.T, table map[string]string) {
	t.Helper()
	old := proxyLookup
	proxyLookup = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if a, ok := table[host]; ok {
			return []net.IPAddr{{IP: net.ParseIP(a)}}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	t.Cleanup(func() { proxyLookup = old })
}

// guardedClient is a client whose transport goes through apply() with
// private targets blocked. The dialer itself is unguarded so the test can
// reach its proxy on loopback (the real dialer refuses a loopback proxy,
// TestPrivateProxyIsRefusedUpFront).
func guardedClient(proxy string, roots *x509.CertPool, connectTo map[string]string) *http.Client {
	pu, _ := url.Parse(proxy)
	t := &http.Transport{DialContext: (&net.Dialer{}).DialContext, TLSClientConfig: &tls.Config{RootCAs: roots}}
	return &http.Client{Transport: TransportOptions{Proxy: pu, ConnectTo: connectTo}.apply(t, addrPolicy{})}
}

// The regression: through a proxy the dialer only saw the proxy, so a name
// that resolves to a private address went to the proxy untouched. Now the
// guard resolves it here and refuses it before the proxy hears of it, for
// http:// (forward) and https:// (tunnel) targets and SOCKS5.
func TestProxyGuardRefusesPrivateTargets(t *testing.T) {
	fakeDNS(t, map[string]string{"intranet.example": "10.1.2.3", "meta.example": "169.254.169.254", "v6.example": "fd00::1"})
	for _, socks := range []bool{false, true} {
		p := startFakeProxy(t, socks, "127.0.0.1:1")
		scheme := "http://"
		if socks {
			scheme = "socks5://"
		}
		c := guardedClient(scheme+p.ln.Addr().String(), nil, map[string]string{"public.example:80": "127.0.0.1:80"})
		for _, target := range []string{
			"http://intranet.example/", "https://intranet.example/", "http://meta.example/latest/",
			"https://v6.example/", "http://localhost/", "http://10.0.0.1/", "https://[::1]/",
			"http://public.example/", // --connect-to to loopback
		} {
			_, err := c.Get(target)
			if !errors.Is(err, errPrivateAddress) {
				t.Errorf("socks=%v %s: err %v, want the private-address refusal", socks, target, err)
			}
		}
		if asked, _, _ := p.seen(); len(asked) != 0 {
			t.Errorf("socks=%v: the proxy was asked for %v", socks, asked)
		}
		// A name that does not resolve here is not left to the proxy.
		if _, err := c.Get("https://only-the-proxy-knows.example/"); err == nil || !strings.Contains(err.Error(), "no such host") {
			t.Errorf("socks=%v unresolvable name: %v", socks, err)
		}
	}
}

// Public targets go through, and the proxy is only ever given the checked IP:
// CONNECT 203.0.113.7:443 (TLS then checks the certificate for the URL's
// host through the tunnel), GET http://203.0.113.7:8080/ with the original
// Host header, and a SOCKS5 IPv4 address. Proxy credentials still go along.
func TestProxyGuardPinsThePublicAddress(t *testing.T) {
	fakeDNS(t, map[string]string{"example.com": "203.0.113.7"})
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "tls:"+r.Host) }))
	defer tlsSrv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(tlsSrv.Certificate()) // valid for example.com
	backend := strings.TrimPrefix(tlsSrv.URL, "https://")

	p := startFakeProxy(t, false, backend)
	c := guardedClient("http://alice:pw@"+p.ln.Addr().String(), roots, nil)
	body := func(u string) string {
		t.Helper()
		resp, err := c.Get(u)
		if err != nil {
			t.Fatalf("%s: %v", u, err)
		}
		defer resp.Body.Close()
		if resp.Request.URL.Host != strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")[:len(resp.Request.URL.Host)] {
			t.Errorf("%s: response request host %s, want the URL's", u, resp.Request.URL.Host)
		}
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	if got := body("https://example.com/"); got != "tls:example.com" {
		t.Errorf("https through the tunnel: %q", got)
	}
	if got := body("http://example.com:8080/x?a=1"); got != "fwd" {
		t.Errorf("http forward: %q", got)
	}
	asked, hosts, auth := p.seen()
	if strings.Join(asked, ",") != "203.0.113.7:443,203.0.113.7:8080" || strings.Join(hosts, ",") != "example.com:8080 /x?a=1" {
		t.Errorf("proxy asked for %v, Host headers %v", asked, hosts)
	}
	if len(auth) != 2 || auth[0] != "Basic YWxpY2U6cHc=" || auth[1] != auth[0] {
		t.Errorf("proxy credentials %v", auth)
	}

	sp := startFakeProxy(t, true, backend)
	c = guardedClient("socks5://"+sp.ln.Addr().String(), roots, nil)
	if got := body("https://example.com/"); got != "tls:example.com" {
		t.Errorf("https through socks5: %q", got)
	}
	if asked, _, _ := sp.seen(); strings.Join(asked, ",") != "203.0.113.7:443" {
		t.Errorf("socks5 asked for %v, want the IP only", asked)
	}
}

// A proxy that refuses the CONNECT (502, 403) is an error for that request:
// it used to close a nil connection and crash the run.
func TestProxyGuardRefusedTunnelIsAnError(t *testing.T) {
	fakeDNS(t, map[string]string{"example.com": "203.0.113.7"})
	p := startFakeProxy(t, false, "127.0.0.1:1")
	p.setRefuse("203.0.113.7:443")
	c := guardedClient("http://"+p.ln.Addr().String(), nil, nil)
	if _, err := c.Get("https://example.com/"); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("err %v, want the proxy's refusal", err)
	}
}
