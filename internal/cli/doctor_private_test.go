package cli

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// doctor's private check missed ranges brench run refuses (100.64/10,
// *.localhost), and its probe dialled with no guard, so a name that resolved
// differently at dial time (or a range the check missed) was contacted
// without --allow-private.
func TestDoctorNeverContactsPrivateTargetsWithoutAllowPrivate(t *testing.T) {
	env := fakeDoctorEnv()
	env.lookupIP = func(h string) ([]net.IP, error) {
		if h == "cgnat.example" {
			return []net.IP{net.ParseIP("100.64.1.2")}, nil
		}
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}
	for _, u := range []string{"http://100.64.0.1/", "http://cgnat.example/", "http://app.localhost:3000/"} {
		if !targetIsPrivate(env, u) {
			t.Errorf("%s: not seen as private", u)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	if pr := probeTarget(srv.URL, false); !errors.Is(pr.connectErr, errDoctorPrivate) {
		t.Fatalf("guarded probe of %s: %+v", srv.URL, pr)
	}
	if pr := probeTarget(srv.URL, true); pr.status != 200 {
		t.Fatalf("probe with --allow-private: %+v", pr)
	}
	env.probe = func(string, bool) probeResult { return probeResult{connectErr: errDoctorPrivate} }
	if c := checkReachable(env, "http://rebind.example/", false, false, false); c.Status != docInfo {
		t.Fatalf("dial-time refusal reported as %s: %s", c.Status, c.Finding)
	}
}
