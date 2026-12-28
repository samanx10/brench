package envexpand

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/samanx10/brench/internal/hostlist"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// CheckHosts refuses a config that would send a filled-in ${env:NAME} value
// to a host the operator did not list (brench serve and brench mcp
// --env-hosts). Call it on the config as submitted, before Config fills it:
// it reads no variable and quotes no value, only the host.
//
// Every place a request of the run can go is checked, not only the fields
// that hold a placeholder: a scenario step can copy a filled value into a
// later step ({{.Prev...}}, extract), and a proxy, connection.resolve or
// connection.connectTo entry decides where a listed host's requests really
// go. A host built from a template or a placeholder is refused, since it is
// only known per request. who names the setting, e.g. "brench serve
// --env-hosts".
func CheckHosts(cfg models.TestConfig, l *hostlist.List, who string) error {
	grpc := cfg.Protocol == models.ProtocolGRPC
	if strings.TrimSpace(cfg.URL) != "" {
		if err := checkTarget("url", cfg.URL, grpc, l, who); err != nil {
			return err
		}
	}
	if cfg.Scenario != nil {
		for i, st := range cfg.Scenario.Steps {
			if err := checkTarget(fmt.Sprintf("scenario.steps[%d].url", i), st.URL, false, l, who); err != nil {
				return err
			}
		}
	}
	c := cfg.Connection
	if c == nil {
		return nil
	}
	if p := strings.TrimSpace(c.Proxy); p != "" {
		u, _, err := loadtest.ParseProxy(p)
		if err != nil {
			return err
		}
		if u != nil {
			if err := checkHostPort("connection.proxy", u.Hostname(), portOf(u), l, who); err != nil {
				return err
			}
		}
	}
	for i, r := range c.Resolve {
		_, to, err := loadtest.ParseResolve(r)
		if err != nil {
			return err
		}
		if err := checkAddr(fmt.Sprintf("connection.resolve[%d]", i), to, l, who); err != nil {
			return err
		}
	}
	for i, r := range c.ConnectTo {
		_, to, err := loadtest.ParseConnectTo(r)
		if err != nil {
			return err
		}
		if err := checkAddr(fmt.Sprintf("connection.connectTo[%d]", i), to, l, who); err != nil {
			return err
		}
	}
	return nil
}

// CheckGRPCTarget is CheckHosts for a bare gRPC host:port target
// (POST /api/grpc/methods with headers).
func CheckGRPCTarget(field, target string, l *hostlist.List, who string) error {
	return checkTarget(field, target, true, l, who)
}

// placeholder stands in for a {{template}} or ${env:...} while a URL is
// parsed, so a host made of one can be told apart from a written host.
const placeholder = "brench-filled-in"

var filled = regexp.MustCompile(`(?s)\{\{.*?(\}\}|$)|\$\{env:[^}]*(\}|$)`)

func checkTarget(field, raw string, grpc bool, l *hostlist.List, who string) error {
	masked := filled.ReplaceAllString(strings.TrimSpace(raw), placeholder)
	var host, port string
	if grpc {
		h, p, err := net.SplitHostPort(masked)
		if err != nil || h == "" {
			return fmt.Errorf("%s must be host:port to be checked against %s", field, who)
		}
		host, port = h, p
	} else {
		if _, rest, ok := strings.Cut(masked, "://"); ok {
			auth := rest
			if i := strings.IndexAny(auth, "/?#"); i >= 0 {
				auth = auth[:i]
			}
			if i := strings.LastIndex(auth, "@"); i >= 0 {
				auth = auth[i+1:] // a filled password is fine
			}
			if strings.Contains(auth, placeholder) {
				return templated(field, who)
			}
		}
		u, err := url.Parse(masked)
		if err != nil || u.Host == "" {
			return fmt.Errorf("%s names no host that can be checked against %s: write the URL out, for example https://api.example.com/path", field, who)
		}
		if strings.Contains(u.Host, placeholder) {
			return templated(field, who)
		}
		host, port = u.Hostname(), portOf(u)
	}
	if strings.Contains(host, placeholder) || strings.Contains(port, placeholder) {
		return templated(field, who)
	}
	return checkHostPort(field, host, port, l, who)
}

func templated(field, who string) error {
	return fmt.Errorf("%s builds its host from a template or placeholder: with ${env:NAME} values the host must be written out, so it can be checked against %s", field, who)
}

func checkAddr(field, hostport string, l *hostlist.List, who string) error {
	h, p, err := net.SplitHostPort(hostport)
	if err != nil {
		return fmt.Errorf("%s: %v", field, err)
	}
	return checkHostPort(field, h, p, l, who)
}

func checkHostPort(field, host, port string, l *hostlist.List, who string) error {
	if l.Allows(host, port) {
		return nil
	}
	return fmt.Errorf("${env:NAME} values are sent only to the hosts in %s; %s goes to %s, which is not listed: the operator must add it, or send the config without placeholders",
		who, field, hostlist.HostPort(host, port))
}

func portOf(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return hostlist.DefaultPort(u.Scheme)
}
