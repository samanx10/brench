package loadtest

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// fakeDNS answers target lookups from a table for the duration of a test.
func fakeTargetDNS(t *testing.T, table map[string][]string) {
	t.Helper()
	old := lookupIP
	lookupIP = func(host string) ([]net.IP, error) {
		var ips []net.IP
		for _, s := range table[strings.ToLower(host)] {
			ips = append(ips, net.ParseIP(s))
		}
		if len(ips) == 0 {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return ips, nil
	}
	t.Cleanup(func() { lookupIP = old })
}

// --allow-loopback allows this machine only: loopback literals and
// localhost names pass; every other private range, the unspecified
// addresses and names that resolve to a private address stay blocked.
func TestLoopbackPolicyCheckTarget(t *testing.T) {
	fakeTargetDNS(t, map[string][]string{
		"public.example":   {"93.184.216.34"},
		"intranet.example": {"10.1.2.3"},
		"mixed.example":    {"127.0.0.1", "192.168.1.9"},
		"self.example":     {"127.0.0.1", "::1"},
		"cgnat.example":    {"100.64.0.7"},
	})
	cases := []struct {
		url                        string
		none, loopback, allPrivate bool // allowed under each policy
	}{
		{"http://127.0.0.1:8080/", false, true, true},
		{"http://127.9.9.9/", false, true, true},
		{"http://[::1]:8080/", false, true, true},
		{"http://localhost:3000/", false, true, true},
		{"http://LOCALHOST./", false, true, true},
		{"http://api.localhost/", false, true, true},
		{"http://self.example/", false, true, true},
		{"http://0.0.0.0:8080/", false, false, true},
		{"http://[::]:8080/", false, false, true},
		{"http://10.0.0.1/", false, false, true},
		{"http://172.16.5.5/", false, false, true},
		{"http://192.168.1.1/", false, false, true},
		{"http://169.254.169.254/latest/meta-data/", false, false, true},
		{"http://[fe80::1]/", false, false, true},
		{"http://[fd00::1]/", false, false, true},
		{"http://100.64.0.1/", false, false, true},
		{"http://intranet.example/", false, false, true},
		{"http://mixed.example/", false, false, true},
		{"http://cgnat.example/", false, false, true},
		{"http://public.example/", true, true, true},
		{"https://93.184.216.34/", true, true, true},
	}
	for _, c := range cases {
		for _, pc := range []struct {
			name string
			p    addrPolicy
			want bool
		}{
			{"default", addrPolicy{}, c.none},
			{"loopback", addrPolicy{loopback: true}, c.loopback},
			{"private", addrPolicy{private: true}, c.allPrivate},
		} {
			err := checkTarget(c.url, pc.p)
			if got := err == nil; got != pc.want {
				t.Errorf("%s %s: allowed=%v, want %v (err %v)", pc.name, c.url, got, pc.want, err)
			}
			if err != nil && !errors.Is(err, ErrPrivateAddress) {
				t.Errorf("%s %s: error does not unwrap to ErrPrivateAddress: %v", pc.name, c.url, err)
			}
		}
	}
}

// The refusal says what to do next: a loopback target names the narrower
// switch; a private target under --allow-loopback names --allow-private.
func TestLoopbackPolicyMessages(t *testing.T) {
	err := checkTarget("http://127.0.0.1:9/", addrPolicy{})
	if err == nil || !strings.Contains(err.Error(), "--allow-loopback") || !strings.Contains(err.Error(), "--allow-private") {
		t.Errorf("loopback refusal: %v", err)
	}
	err = checkTarget("http://10.0.0.1/", addrPolicy{})
	if err == nil || strings.Contains(err.Error(), "--allow-loopback") {
		t.Errorf("a private-network refusal must not suggest --allow-loopback: %v", err)
	}
	err = checkTarget("http://10.0.0.1/", addrPolicy{loopback: true})
	if err == nil || !strings.Contains(err.Error(), "only loopback targets are allowed") || !strings.Contains(err.Error(), "--allow-private") {
		t.Errorf("refusal under --allow-loopback: %v", err)
	}
}

// The dialer is the guard that sees the real address (after DNS, every
// redirect hop): under --allow-loopback it connects to 127.0.0.1 and refuses
// a private address and a redirect into the private network.
func TestLoopbackPolicyDialerAndRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hop" {
			http.Redirect(w, r, "http://192.168.77.1/", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	limits := models.Limits{AllowLoopback: true}
	client := newHTTPClient(models.TestConfig{TimeoutSeconds: 2}, limits, 1, nil, -1)

	resp, err := client.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("loopback refused under --allow-loopback: %v", err)
	}
	resp.Body.Close()

	if _, err := client.Get(srv.URL + "/hop"); err == nil || !errors.Is(err, ErrPrivateAddress) {
		t.Errorf("redirect into the private network: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://10.255.255.1:9/", nil)
	if _, err := client.Do(req); err == nil || !errors.Is(err, ErrPrivateAddress) {
		t.Errorf("dial to 10.255.255.1 under --allow-loopback: %v", err)
	}

	strict := newHTTPClient(models.TestConfig{TimeoutSeconds: 2}, models.Limits{}, 1, nil, -1)
	if _, err := strict.Get(srv.URL + "/"); err == nil || !errors.Is(err, ErrPrivateAddress) {
		t.Errorf("loopback dial allowed with no switch: %v", err)
	}
}

// A run validated with AllowLoopback takes 127.0.0.1 and refuses the rest;
// --resolve/--connect-to to a private address is refused too.
func TestLoopbackPolicyValidateConfig(t *testing.T) {
	l := models.DefaultLimits()
	l.AllowLoopback = true
	ok := models.TestConfig{URL: "http://127.0.0.1:8080/", Method: "GET", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 5}
	if err := ValidateConfig(ok, l); err != nil {
		t.Fatalf("loopback refused: %v", err)
	}
	bad := ok
	bad.URL = "http://192.168.0.10/"
	if err := ValidateConfig(bad, l); err == nil {
		t.Fatal("192.168.0.10 allowed under --allow-loopback")
	}
	o := TransportOptions{ConnectTo: map[string]string{"api.example:443": "10.0.0.2:443"}}
	if err := o.checkPrivate(policyOf(l)); err == nil {
		t.Error("--connect-to 10.0.0.2 allowed under --allow-loopback")
	}
	o = TransportOptions{ConnectTo: map[string]string{"api.example:443": "127.0.0.1:8443"}}
	if err := o.checkPrivate(policyOf(l)); err != nil {
		t.Errorf("--connect-to 127.0.0.1 refused under --allow-loopback: %v", err)
	}
	pu, _ := url.Parse("http://127.0.0.1:8080")
	if err := (TransportOptions{Proxy: pu}).checkPrivate(addrPolicy{}); err == nil || !strings.Contains(err.Error(), "--allow-loopback") {
		t.Errorf("a loopback proxy refusal must name --allow-loopback: %v", err)
	}
	if err := (TransportOptions{Proxy: pu}).checkPrivate(policyOf(l)); err != nil {
		t.Errorf("a loopback proxy under --allow-loopback: %v", err)
	}
	if !BlockedIP(net.ParseIP("10.0.0.1"), l) || BlockedIP(net.ParseIP("127.0.0.1"), l) || BlockedIP(net.ParseIP("8.8.8.8"), models.Limits{}) {
		t.Error("BlockedIP disagrees with the policy")
	}
}

// Through a proxy, brench resolves the target itself: a name resolving to a
// private address stays refused under --allow-loopback; a loopback IP is
// handed to the proxy as allowed.
func TestLoopbackPolicyProxyGuard(t *testing.T) {
	pu, _ := url.Parse("http://203.0.113.5:3128")
	g := newProxyGuard(pu, (&net.Dialer{}).DialContext, nil, nil, addrPolicy{loopback: true})
	d := &dnsTable{m: map[string][]string{}}
	d.set("inner.example", "10.9.9.9")
	g.lookup = d.lookup
	if _, _, err := g.resolve(context.Background(), "inner.example:80"); !errors.Is(err, ErrPrivateAddress) {
		t.Errorf("name -> 10.9.9.9 through the proxy: %v", err)
	}
	if _, _, err := g.resolve(context.Background(), "127.0.0.1:80"); err != nil {
		t.Errorf("127.0.0.1 through the proxy under --allow-loopback: %v", err)
	}
}
