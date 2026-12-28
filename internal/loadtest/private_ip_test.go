package loadtest

import (
	"net"
	"testing"
)

// http://[::]:port/ connects to the local host on Linux and macOS; it and
// the CGNAT/Tailscale range must count as private.
func TestPrivateIPCoversUnspecifiedAndSharedSpace(t *testing.T) {
	for _, s := range []string{"::", "0.0.0.0", "100.64.0.1", "100.100.100.100", "100.127.255.255", "::ffff:100.64.0.1"} {
		if !isPrivateIP(net.ParseIP(s)) {
			t.Errorf("isPrivateIP(%s) = false", s)
		}
	}
	for _, s := range []string{"100.63.255.255", "100.128.0.1", "8.8.8.8", "2001:4860:4860::8888"} {
		if isPrivateIP(net.ParseIP(s)) {
			t.Errorf("isPrivateIP(%s) = true", s)
		}
	}
	if err := checkTarget("http://[::]:19011/", addrPolicy{}); err == nil {
		t.Error("checkTarget accepted http://[::]:19011/ with private targets off")
	}
}
