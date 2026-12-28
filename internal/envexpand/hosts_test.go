package envexpand

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/hostlist"
	"github.com/samanx10/brench/internal/models"
)

func TestCheckHosts(t *testing.T) {
	l := hostlist.MustParse("api.example.com,*.svc.example.com,127.0.0.1:20900,[::1]:20901,proxy.example.com:3128,203.0.113.7")
	const who = "brench serve --env-hosts"
	step := func(urls ...string) *models.Scenario {
		sc := &models.Scenario{}
		for _, u := range urls {
			sc.Steps = append(sc.Steps, models.Step{URL: u})
		}
		return sc
	}
	for _, tc := range []struct {
		name string
		cfg  models.TestConfig
		err  string // "" = allowed
	}{
		{name: "listed", cfg: models.TestConfig{URL: "https://api.example.com/v1?k=${env:TOKEN}"}},
		{name: "case and trailing dot", cfg: models.TestConfig{URL: "https://API.Example.COM./"}},
		{name: "userinfo placeholder", cfg: models.TestConfig{URL: "https://ann:${env:PW}@api.example.com/"}},
		{name: "subdomain", cfg: models.TestConfig{URL: "https://a.b.svc.example.com/"}},
		{name: "apex of wildcard", cfg: models.TestConfig{URL: "https://svc.example.com/"}, err: "goes to svc.example.com:443, which is not listed"},
		{name: "unlisted", cfg: models.TestConfig{URL: "https://evil.example/?x=${env:TOKEN}"}, err: "url goes to evil.example:443"},
		{name: "userinfo trick", cfg: models.TestConfig{URL: "https://api.example.com@evil.example/"}, err: "evil.example:443"},
		{name: "port listed", cfg: models.TestConfig{URL: "http://127.0.0.1:20900/"}},
		{name: "port unlisted", cfg: models.TestConfig{URL: "http://127.0.0.1:20901/"}, err: "127.0.0.1:20901"},
		{name: "default port unlisted", cfg: models.TestConfig{URL: "http://127.0.0.1/"}, err: "127.0.0.1:80"},
		{name: "ipv6", cfg: models.TestConfig{URL: "http://[::1]:20901/"}},
		{name: "ipv6 other port", cfg: models.TestConfig{URL: "http://[::1]:20900/"}, err: "[::1]:20900"},
		{name: "template host", cfg: models.TestConfig{URL: "https://{{.Vars.host}}/x"}, err: "url builds its host from a template"},
		{name: "template subdomain", cfg: models.TestConfig{URL: "https://{{.Data.t}}.svc.example.com/x"}, err: "builds its host"},
		{name: "placeholder host", cfg: models.TestConfig{URL: "https://${env:HOST}/x"}, err: "builds its host"},
		{name: "placeholder port", cfg: models.TestConfig{URL: "http://127.0.0.1:${env:PORT}/x"}, err: "builds its host"},
		{name: "template path ok", cfg: models.TestConfig{URL: "https://api.example.com/{{.Data.id}}?t=${env:T}"}},
		{name: "no host", cfg: models.TestConfig{URL: "http:///${env:TOKEN}"}, err: "names no host"},
		{name: "no scheme", cfg: models.TestConfig{URL: "api.example.com/${env:TOKEN}"}, err: "names no host"},
		{name: "scenario step unlisted", cfg: models.TestConfig{Scenario: step("https://api.example.com/login", "https://evil.example/{{.Prev.token}}")}, err: "scenario.steps[1].url goes to evil.example:443"},
		{name: "scenario all listed", cfg: models.TestConfig{Scenario: step("https://api.example.com/login", "https://x.svc.example.com/")}},
		{name: "websocket", cfg: models.TestConfig{Protocol: models.ProtocolWebSocket, URL: "wss://api.example.com/socket"}},
		{name: "websocket unlisted", cfg: models.TestConfig{Protocol: models.ProtocolWebSocket, URL: "ws://evil.example/socket"}, err: "evil.example:80"},
		{name: "grpc", cfg: models.TestConfig{Protocol: models.ProtocolGRPC, URL: "127.0.0.1:20900"}},
		{name: "grpc unlisted", cfg: models.TestConfig{Protocol: models.ProtocolGRPC, URL: "evil.example:443"}, err: "url goes to evil.example:443"},
		{name: "grpc not host:port", cfg: models.TestConfig{Protocol: models.ProtocolGRPC, URL: "evil.example"}, err: "must be host:port"},
		{name: "proxy listed", cfg: models.TestConfig{URL: "http://api.example.com/", Connection: &models.ConnectionOptions{Proxy: "proxy.example.com:3128"}}},
		{name: "proxy unlisted", cfg: models.TestConfig{URL: "http://api.example.com/", Connection: &models.ConnectionOptions{Proxy: "http://evil.example:3128"}}, err: "connection.proxy goes to evil.example:3128"},
		{name: "resolve listed", cfg: models.TestConfig{URL: "https://api.example.com/", Connection: &models.ConnectionOptions{Resolve: []string{"api.example.com:443:203.0.113.7"}}}},
		{name: "resolve unlisted", cfg: models.TestConfig{URL: "https://api.example.com/", Connection: &models.ConnectionOptions{Resolve: []string{"api.example.com:443:198.51.100.9"}}}, err: "connection.resolve[0] goes to 198.51.100.9:443"},
		{name: "connectTo unlisted", cfg: models.TestConfig{URL: "https://api.example.com/", Connection: &models.ConnectionOptions{ConnectTo: []string{"api.example.com:443:evil.example:443"}}}, err: "connection.connectTo[0] goes to evil.example:443"},
		{name: "connectTo same host", cfg: models.TestConfig{URL: "https://api.example.com/", Connection: &models.ConnectionOptions{ConnectTo: []string{"api.example.com:443::8443"}}}},
		{name: "idna", cfg: models.TestConfig{URL: "https://bücher.svc.example.com/"}},
	} {
		err := CheckHosts(tc.cfg, l, who)
		switch {
		case tc.err == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("%s: error %v, want %q", tc.name, err, tc.err)
		case tc.err != "" && !strings.Contains(err.Error(), who):
			t.Errorf("%s: %v does not name %s", tc.name, err, who)
		}
	}
	if err := CheckHosts(models.TestConfig{URL: "https://api.example.com/"}, nil, who); err == nil {
		t.Fatal("a nil list allows nothing")
	}
}
