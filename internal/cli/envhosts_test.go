package cli

import (
	"strings"
	"testing"
)

// --expand-env without --env-hosts is a usage error that says what to add,
// for brench mcp and brench serve; --env-hosts alone or malformed too.
func TestExpandEnvNeedsEnvHosts(t *testing.T) {
	for _, cmd := range []string{"mcp", "serve"} {
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"--expand-env", "--env-allow", "TOKEN"}, "--expand-env needs --env-hosts HOST[,HOST2]"},
			{[]string{"--env-hosts", "api.example.com"}, "--env-hosts has no effect without --expand-env"},
			{[]string{"--expand-env", "--env-allow", "TOKEN", "--env-hosts", "https://api.example.com/"}, "--env-hosts: \"https://api.example.com/\": not a host"},
		} {
			a, _, errb, _ := testApp(t)
			args := append([]string{cmd, "--port", "0"}, tc.args...)
			if cmd == "mcp" {
				args = append([]string{cmd}, tc.args...)
			}
			if code := a.Main(args); code != ExitUsage || !strings.Contains(errb.String(), tc.want) {
				t.Errorf("brench %v: exit %d, %s", args, code, errb)
			}
		}
	}
}
