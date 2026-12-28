package cli

import (
	"strings"
	"testing"
)

// --allow-loopback (or ALLOW_LOOPBACK=true) runs against this machine and
// still refuses the private network, with a message that names the wider
// switch.
func TestAllowLoopbackFlag(t *testing.T) {
	srv := target(t)
	cases := []struct {
		name string
		args []string
		env  map[string]string
		code int
		msg  string
	}{
		{"loopback, no switch", []string{"run", srv.URL, "-n", "3", "--no-save", "-q"}, nil, ExitUsage, "--allow-loopback"},
		{"loopback, flag", []string{"run", srv.URL, "-n", "3", "--no-save", "-q", "--allow-loopback"}, nil, ExitOK, ""},
		{"loopback, env", []string{"run", srv.URL, "-n", "3", "--no-save", "-q"}, map[string]string{"ALLOW_LOOPBACK": "true"}, ExitOK, ""},
		{"private network, flag", []string{"run", "http://192.168.0.1/", "-n", "3", "--no-save", "-q", "--allow-loopback"}, nil, ExitUsage, "only loopback targets are allowed"},
		{"unspecified, flag", []string{"run", "http://0.0.0.0:9/", "-n", "3", "--no-save", "-q", "--allow-loopback"}, nil, ExitUsage, "only loopback targets are allowed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, _, errb, _ := testApp(t)
			a.getenv = func(k string) string { return c.env[k] }
			if code := a.Main(c.args); code != c.code {
				t.Fatalf("exit %d, want %d: %s", code, c.code, errb)
			}
			if c.msg != "" && !strings.Contains(errb.String(), c.msg) {
				t.Errorf("stderr lacks %q: %s", c.msg, errb)
			}
		})
	}
}
