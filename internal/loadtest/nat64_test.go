package loadtest

import (
	"net"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// On a NAT64 network (IPv6-only hosts, DNS64) 64:ff9b::10.0.0.1 reaches
// 10.0.0.1 through the translator: an IPv6 address that embeds a private
// IPv4 address is as private as that address. 64:ff9b:1::/48 is the
// local-use NAT64 prefix (RFC 8215), private by definition.
func TestNAT64EmbeddedPrivate(t *testing.T) {
	for addr, want := range map[string]bool{
		"64:ff9b::10.0.0.1":        true,
		"64:ff9b::a00:1":           true,
		"64:ff9b::192.168.1.1":     true,
		"64:ff9b::127.0.0.1":       true,
		"64:ff9b::169.254.169.254": true,
		"64:ff9b::100.64.0.1":      true,
		"64:ff9b::0.0.0.0":         true,
		"64:ff9b::8.8.8.8":         false,
		"64:ff9b::203.0.113.7":     false,
		"64:ff9b:1::8.8.8.8":       true,
		"64:ff9b:1:ab::1":          true,
		"::10.0.0.1":               true, // IPv4-compatible (deprecated)
		"::8.8.8.8":                false,
		"2001:db8::1":              false,
		"64:ff9c::10.0.0.1":        false,
	} {
		ip := net.ParseIP(addr)
		if got := isPrivateIP(ip); got != want {
			t.Errorf("isPrivateIP(%s) = %v, want %v", addr, got, want)
		}
	}
	// the loopback opt-in is this machine only: a translated 127.0.0.1 is not
	l := models.DefaultLimits()
	l.AllowLoopback = true
	if !BlockedIP(net.ParseIP("64:ff9b::127.0.0.1"), l) {
		t.Fatal("--allow-loopback let a NAT64 address through")
	}
	if err := ValidateConfig(models.TestConfig{URL: "http://[64:ff9b::a00:1]:8080/", Method: "GET", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 1}, models.DefaultLimits()); err == nil {
		t.Fatal("a NAT64 address of 10.0.0.1 was accepted as a target")
	}
}
