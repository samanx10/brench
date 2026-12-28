package loadtest

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// dnsTable is a fake resolver whose answers a test can change.
type dnsTable struct {
	mu    sync.Mutex
	m     map[string][]string
	err   error // answered instead, when set
	calls int
}

func (d *dnsTable) set(host string, ips ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.m[host] = ips
}

func (d *dnsTable) fail(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.err = err
}

func (d *dnsTable) lookup(_ context.Context, host string) ([]net.IPAddr, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls++
	if d.err != nil {
		return nil, d.err
	}
	ips, ok := d.m[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	out := make([]net.IPAddr, len(ips))
	for i, s := range ips {
		out[i] = net.IPAddr{IP: net.ParseIP(s)}
	}
	return out, nil
}

func ttlGuard(t *testing.T, proxy string) (*proxyGuard, *dnsTable, *time.Time) {
	t.Helper()
	pu, _ := url.Parse(proxy)
	g := newProxyGuard(pu, (&net.Dialer{}).DialContext, nil, nil, addrPolicy{})
	d := &dnsTable{m: map[string][]string{}}
	g.lookup = d.lookup
	clock := time.Unix(1_000_000, 0)
	g.now = func() time.Time { return clock }
	return g, d, &clock
}

func mustPin(t *testing.T, g *proxyGuard, hp, want string) {
	t.Helper()
	got, err := g.pin(context.Background(), hp)
	if err != nil || got != want {
		t.Fatalf("pin %s = %q, %v; want %q", hp, got, err, want)
	}
}

// A pin lasts pinTTL; then the name is resolved and checked again. A move
// to another public address is followed, a move to a private one (DNS
// rebinding) is refused, and so is an answer that mixes the two.
func TestProxyGuardReresolvesAfterTTL(t *testing.T) {
	g, d, clock := ttlGuard(t, "http://203.0.113.200:3128")
	d.set("api.example", "2001:db8::1", "203.0.113.7")
	mustPin(t, g, "api.example:443", "203.0.113.7:443") // IPv4 first
	d.set("api.example", "203.0.113.8")
	*clock = clock.Add(pinTTL - time.Second)
	mustPin(t, g, "API.example:443", "203.0.113.7:443") // still pinned
	*clock = clock.Add(2 * time.Second)
	mustPin(t, g, "api.example:443", "203.0.113.8:443") // followed
	calls := d.calls

	d.set("api.example", "10.0.0.5")
	*clock = clock.Add(pinTTL)
	if _, err := g.pin(context.Background(), "api.example:443"); !errors.Is(err, errPrivateAddress) {
		t.Fatalf("rebound to a private address: %v", err)
	}
	if _, err := g.pin(context.Background(), "api.example:443"); !errors.Is(err, errPrivateAddress) || d.calls != calls+2 {
		t.Fatalf("the old public address must not come back: %v (lookups %d)", err, d.calls-calls)
	}
	d.set("api.example", "203.0.113.9", "192.168.1.1")
	if _, err := g.pin(context.Background(), "api.example:443"); !errors.Is(err, errPrivateAddress) {
		t.Fatalf("a mixed answer: %v", err)
	}
	// An IP literal is never looked up.
	calls = d.calls
	mustPin(t, g, "198.51.100.4:80", "198.51.100.4:80")
	*clock = clock.Add(10 * pinTTL)
	mustPin(t, g, "198.51.100.4:80", "198.51.100.4:80")
	if d.calls != calls {
		t.Errorf("an IP target was looked up")
	}
}

// When DNS is down at re-resolution time the checked addresses stay in use
// for pinRetry; a name that no longer exists is not used any more.
func TestProxyGuardKeepsCheckedAddressWhileDNSIsDown(t *testing.T) {
	g, d, clock := ttlGuard(t, "http://203.0.113.200:3128")
	d.set("api.example", "203.0.113.7")
	mustPin(t, g, "api.example:80", "203.0.113.7:80")
	d.fail(&net.DNSError{Err: "timeout", Name: "api.example", IsTimeout: true, IsTemporary: true})
	*clock = clock.Add(pinTTL)
	mustPin(t, g, "api.example:80", "203.0.113.7:80")
	calls := d.calls
	*clock = clock.Add(pinRetry / 2)
	mustPin(t, g, "api.example:80", "203.0.113.7:80")
	if d.calls != calls {
		t.Errorf("looked up again within pinRetry")
	}
	d.fail(nil)
	d.mu.Lock()
	delete(d.m, "api.example")
	d.mu.Unlock()
	*clock = clock.Add(pinRetry)
	if _, err := g.pin(context.Background(), "api.example:80"); err == nil || !strings.Contains(err.Error(), "no such host") {
		t.Fatalf("a name gone from DNS: %v", err)
	}
}

// A tunnel the proxy cannot open moves the pin to the next checked address
// of the same answer; after every address failed the next dial resolves
// again. Every address the proxy is asked for is one brench checked.
func TestProxyGuardMovesOnWhenATunnelFails(t *testing.T) {
	backend := startEchoBackend(t)
	p := startFakeProxy(t, false, backend)
	p.setRefuse("203.0.113.7:443")
	g, d, _ := ttlGuard(t, "http://"+p.ln.Addr().String())
	d.set("api.example", "203.0.113.7", "203.0.113.8")
	ctx := context.Background()
	if _, err := g.dialContext(ctx, "tcp", "api.example:443"); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("first tunnel: %v, want the proxy's 502", err)
	}
	c, err := g.dialContext(ctx, "tcp", "api.example:443")
	if err != nil {
		t.Fatalf("second tunnel: %v", err)
	}
	c.Close()
	if asked, _, _ := p.seen(); strings.Join(asked, ",") != "203.0.113.7:443,203.0.113.8:443" {
		t.Errorf("proxy asked for %v", asked)
	}

	// Both refused: the third dial looks the name up again.
	p.setRefuse("203.0.113.8:443")
	g.unreachable("api.example:443", "203.0.113.8:443")
	calls := d.calls
	d.set("api.example", "203.0.113.9")
	c, err = g.dialContext(ctx, "tcp", "api.example:443")
	if err != nil || d.calls != calls+1 {
		t.Fatalf("after every address failed: %v (lookups %d)", err, d.calls-calls)
	}
	c.Close()
}

// startEchoBackend is a TCP server that accepts and closes nothing: enough
// for a tunnel to open.
func startEchoBackend(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = c.Read(make([]byte, 1)); c.Close() }()
		}
	}()
	return ln.Addr().String()
}
