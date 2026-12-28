package hostlist

import (
	"net/url"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		in, want, err string
	}{
		{in: "api.example.com", want: "api.example.com"},
		{in: " API.Example.COM. , api.example.com", want: "api.example.com"},
		{in: "api.example.com:8443", want: "api.example.com:8443"},
		{in: "*.Example.com", want: "*.example.com"},
		{in: "*.example.com:443", want: "*.example.com:443"},
		{in: "bücher.example", want: "xn--bcher-kva.example"},
		{in: "XN--BCHER-KVA.example", want: "xn--bcher-kva.example"},
		{in: "127.0.0.1,127.0.0.1:8080", want: "127.0.0.1,127.0.0.1:8080"},
		{in: "::1", want: "[::1]"},
		{in: "[::1]", want: "[::1]"},
		{in: "[::1]:8080", want: "[::1]:8080"},
		{in: "[::ffff:10.0.0.1]", want: "10.0.0.1"},
		{in: "host:080", want: "host:80"},
		{in: "", want: ""},
		{in: "https://api.example.com", err: "not a host"},
		{in: "api.example.com/path", err: "not a host"},
		{in: "user@api.example.com", err: "not a host"},
		{in: "*", err: "first label"},
		{in: "*.", err: "not a valid host"},
		{in: "a.*.example.com", err: "first label"},
		{in: "*.127.0.0.1", err: "not an IP"},
		{in: "host:0", err: "1-65535"},
		{in: "host:99999", err: "1-65535"},
		{in: "host:", err: "1-65535"},
		{in: "[example.com]", err: "only an IPv6"},
		{in: "[::1", err: "bracketed"},
	} {
		l, err := Parse(tc.in)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("Parse(%q) error = %v, want %q", tc.in, err, tc.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.in, err)
			continue
		}
		if got := l.String(); got != tc.want {
			t.Errorf("Parse(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAllows(t *testing.T) {
	l := MustParse("api.example.com,*.svc.example.org,pinned.example.net:8443,127.0.0.1:20900,[::1]:20901,10.0.0.5,bücher.example")
	for _, tc := range []struct {
		host, port string
		want       bool
	}{
		{"api.example.com", "443", true},
		{"API.EXAMPLE.COM.", "80", true},
		{"evil.example.com", "443", false},
		{"api.example.com.evil.test", "443", false},
		{"xapi.example.com", "443", false},
		{"a.svc.example.org", "443", true},
		{"a.b.svc.example.org", "1", true},
		{"svc.example.org", "443", false}, // the apex is not a subdomain
		{"xsvc.example.org", "443", false},
		{"pinned.example.net", "8443", true},
		{"pinned.example.net", "443", false},
		{"pinned.example.net", "", false},
		{"127.0.0.1", "20900", true},
		{"127.0.0.1", "20901", false},
		{"127.0.0.2", "20900", false},
		{"::1", "20901", true},
		{"[::1]", "20901", true},
		{"::1", "20900", false},
		{"0:0:0:0:0:0:0:1", "20901", true},
		{"::ffff:10.0.0.5", "80", true},
		{"10.0.0.5", "9", true},
		{"xn--bcher-kva.example", "443", true},
		{"BÜCHER.example", "443", true},
		{"", "443", false},
	} {
		if got := l.Allows(tc.host, tc.port); got != tc.want {
			t.Errorf("Allows(%q, %q) = %v, want %v", tc.host, tc.port, got, tc.want)
		}
	}
	var none *List
	if none.Allows("api.example.com", "443") || none.Len() != 0 {
		t.Fatal("a nil list allows nothing")
	}
}

func TestAllowsURL(t *testing.T) {
	l := MustParse("api.example.com:443,plain.example.com:80,127.0.0.1:20900")
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"https://api.example.com/x", true},
		{"wss://api.example.com/x", true},
		{"http://api.example.com/x", false}, // port 80
		{"https://api.example.com:8443/x", false},
		{"http://plain.example.com", true},
		{"ws://plain.example.com", true},
		{"http://127.0.0.1:20900/", true},
		{"http://127.0.0.1:020900/", true},
		{"http://ann:pw@api.example.com:443/", true},
		{"http://api.example.com@evil.test:443/", false},
	} {
		u, err := url.Parse(tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := l.AllowsURL(u); got != tc.want {
			t.Errorf("AllowsURL(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
