package loadtest

import (
	"encoding/pem"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"net/http"
	"net/http/httptest"

	"github.com/samanx10/brench/internal/models"
)

func serverPEM(srv *httptest.Server) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
}

// Remote callers (serve API, compare base, MCP, agents) may set the safe
// client options but never file paths or a proxy.
func TestCheckRemoteConfigClientOptions(t *testing.T) {
	base := func() models.TestConfig { return models.TestConfig{URL: "https://example.com/"} }
	ok := base()
	ok.TLS = &models.TLSOptions{Insecure: true, SNI: "api.example.com", MinVersion: "1.3", CAPEM: "x"}
	ok.HTTP = &models.HTTPOptions{Version: "2"}
	ok.Connection = &models.ConnectionOptions{ConnectTimeoutMs: 2000, MaxConns: 4, Resolve: []string{"example.com:443:203.0.113.7"}, Proxy: "http://u:p@proxy.example:3128"}
	if err := CheckRemoteConfig(ok); err != nil {
		t.Fatalf("safe subset refused: %v", err)
	}
	for name, mut := range map[string]func(*models.TestConfig){
		"tls.caFile":       func(c *models.TestConfig) { c.TLS = &models.TLSOptions{CAFile: "C:/Users/me/ca.pem"} },
		"tls.certFile":     func(c *models.TestConfig) { c.TLS = &models.TLSOptions{CertFile: "/home/me/c.pem"} },
		"tls.keyFile":      func(c *models.TestConfig) { c.TLS = &models.TLSOptions{KeyFile: "/home/me/k.pem"} },
		"connection.proxy": func(c *models.TestConfig) { c.Connection = &models.ConnectionOptions{Proxy: "env"} },
		"tls.caPem":        func(c *models.TestConfig) { c.TLS = &models.TLSOptions{CAPEM: strings.Repeat("a", MaxCAPEMBytes+1)} },
	} {
		c := base()
		mut(&c)
		err := CheckRemoteConfig(c)
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: got %v, want a refusal naming it", name, err)
		}
		if err != nil && (strings.Contains(err.Error(), "/home/me") || strings.Contains(err.Error(), "u:p")) {
			t.Errorf("%s: error echoes the value: %v", name, err)
		}
	}
}

// resolve and connectTo destinations follow the private-address rule, like
// targets: refused without allowPrivate, accepted with it.
func TestResolveAndConnectToFollowThePrivateRule(t *testing.T) {
	limits := models.DefaultLimits()
	for _, n := range []models.ConnectionOptions{
		{Resolve: []string{"example.com:443:127.0.0.1"}},
		{Resolve: []string{"example.com:443:[::1]"}},
		{Resolve: []string{"example.com:443:10.1.2.3"}},
		{ConnectTo: []string{"example.com:443:localhost:8443"}},
		{ConnectTo: []string{"example.com:443:192.168.1.10:443"}},
	} {
		c := models.TestConfig{URL: "https://example.com/", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 5, Connection: &n}
		limits.AllowPrivate = false
		err := ValidateConfig(c, limits)
		if err == nil || !strings.Contains(err.Error(), "private") {
			t.Errorf("%+v: got %v, want a private-address refusal", n, err)
		}
		limits.AllowPrivate = true
		if err := ValidateConfig(c, limits); err != nil {
			t.Errorf("%+v with allowPrivate: %v", n, err)
		}
	}
	c := models.TestConfig{URL: "https://example.com/", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 5,
		Connection: &models.ConnectionOptions{Resolve: []string{"example.com:443:203.0.113.7"}}}
	limits.AllowPrivate = false
	if err := ValidateConfig(c, limits); err != nil {
		t.Fatalf("public resolve refused: %v", err)
	}
}

func TestValidateClientOptions(t *testing.T) {
	limits := testLimits()
	mk := func(m func(*models.TestConfig)) models.TestConfig {
		c := models.TestConfig{URL: "https://example.com/", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 5}
		m(&c)
		return c
	}
	bad := map[string]models.TestConfig{
		"tls.minVersion":   mk(func(c *models.TestConfig) { c.TLS = &models.TLSOptions{MinVersion: "1.4"} }),
		"tls.caPem":        mk(func(c *models.TestConfig) { c.TLS = &models.TLSOptions{CAPEM: "not pem"} }),
		"tls.insecure":     mk(func(c *models.TestConfig) { c.TLS = &models.TLSOptions{Insecure: true, CAFile: "ca.pem"} }),
		"tls.keyFile":      mk(func(c *models.TestConfig) { c.TLS = &models.TLSOptions{KeyFile: "k.pem"} }),
		"http.version":     mk(func(c *models.TestConfig) { c.HTTP = &models.HTTPOptions{Version: "3"} }),
		"connectTimeoutMs": mk(func(c *models.TestConfig) { c.Connection = &models.ConnectionOptions{ConnectTimeoutMs: -1} }),
		"maxConns":         mk(func(c *models.TestConfig) { c.Connection = &models.ConnectionOptions{MaxConns: -1} }),
		"disableKeepAlive": mk(func(c *models.TestConfig) {
			c.Connection = &models.ConnectionOptions{MaxConns: 2, DisableKeepAlive: true}
		}),
		"resolve": mk(func(c *models.TestConfig) {
			c.Connection = &models.ConnectionOptions{Resolve: []string{"example.com:443:not-an-ip"}}
		}),
		"connectTo": mk(func(c *models.TestConfig) {
			c.Connection = &models.ConnectionOptions{ConnectTo: []string{"example.com:443"}}
		}),
		"proxy": mk(func(c *models.TestConfig) { c.Connection = &models.ConnectionOptions{Proxy: "ftp://x:21"} }),
		"HTTP runs only": mk(func(c *models.TestConfig) {
			c.Protocol, c.URL = models.ProtocolWebSocket, "wss://example.com/"
			c.WebSocket = &models.WebSocketConfig{Message: "hi"}
			c.Connection = &models.ConnectionOptions{MaxConns: 2}
		}),
	}
	for want, c := range bad {
		if err := ValidateConfig(c, limits); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	for _, v := range []string{"", "auto", "1.1", "2", "http2"} {
		c := mk(func(c *models.TestConfig) { c.HTTP = &models.HTTPOptions{Version: v} })
		if err := ValidateConfig(c, limits); err != nil {
			t.Errorf("http.version %q: %v", v, err)
		}
	}
}

func TestRedactClientOptions(t *testing.T) {
	c := models.TestConfig{
		TLS:        &models.TLSOptions{CAFile: `C:\Users\alice\ca.pem`, CertFile: "/home/alice/client.pem", SNI: "x"},
		Connection: &models.ConnectionOptions{Proxy: "http://bob:secret@proxy.example:3128"},
	}
	r := RedactCredentials(c)
	if r.TLS.CAFile != "ca.pem" || r.TLS.CertFile != "client.pem" || r.TLS.SNI != "x" {
		t.Fatalf("tls = %+v", *r.TLS)
	}
	if strings.Contains(r.Connection.Proxy, "secret") || strings.Contains(r.Connection.Proxy, "bob") || !strings.Contains(r.Connection.Proxy, "proxy.example:3128") {
		t.Fatalf("proxy = %q", r.Connection.Proxy)
	}
	if c.TLS.CAFile != `C:\Users\alice\ca.pem` || !strings.Contains(c.Connection.Proxy, "secret") {
		t.Fatal("redaction changed the caller's config")
	}
	if got := redactProxy("bob:secret@proxy:3128"); strings.Contains(got, "secret") {
		t.Fatalf("scheme-less proxy = %q", got)
	}
}

// A config's tls and connection options reach the engine without any
// SetTLSConfig/SetTransportOptions call (the serve API, MCP and agent path):
// an inline CA and SNI trust the test server, resolve sends a made-up host
// to it, and http.version 1.1 keeps an h2 server on HTTP/1.1.
func TestEngineAppliesConfigClientOptions(t *testing.T) {
	srv, _, protos := tlsServer(t, true, 0)
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	cfg := models.TestConfig{
		URL: "https://brench-test.invalid:" + port + "/", DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5,
		TLS:        &models.TLSOptions{CAPEM: serverPEM(srv), SNI: "example.com"},
		HTTP:       &models.HTTPOptions{Version: "1.1"},
		Connection: &models.ConnectionOptions{Resolve: []string{"brench-test.invalid:" + port + ":127.0.0.1"}, ConnectTimeoutMs: 2000},
	}
	fr, _ := runWithOptions(t, cfg, func(*Engine) {})
	if fr.Metrics.TotalRequests == 0 || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("ok %d, failed %d (errors %v)", fr.Metrics.SuccessfulRequests, fr.Metrics.FailedRequests, fr.Errors)
	}
	if got := protoCounts(protos); got["HTTP/2.0"] != 0 {
		t.Fatalf("protocols = %v, want HTTP/1.1 only", got)
	}

	// Without the CA the same run fails the certificate check; insecure
	// skips it.
	cfg.TLS = &models.TLSOptions{SNI: "example.com"}
	fr, _ = runWithOptions(t, cfg, func(*Engine) {})
	if fr.Metrics.SuccessfulRequests != 0 {
		t.Fatalf("untrusted server: %d ok", fr.Metrics.SuccessfulRequests)
	}
	cfg.TLS = &models.TLSOptions{Insecure: true}
	fr, _ = runWithOptions(t, cfg, func(*Engine) {})
	if fr.Metrics.SuccessfulRequests == 0 || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("insecure: ok %d, failed %d", fr.Metrics.SuccessfulRequests, fr.Metrics.FailedRequests)
	}
}

// Explicit SetTransportOptions (the CLI, flags merged over the file) wins
// over the config; a file path in the config is not read by the engine.
func TestEngineConfigClientOptionsRules(t *testing.T) {
	var conns atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5,
		Connection: &models.ConnectionOptions{DisableKeepAlive: true}}
	fr, _ := runWithOptions(t, cfg, func(e *Engine) { e.SetTransportOptions(TransportOptions{MaxConnsPerHost: 1}) })
	// Keep-alive off would dial once per request (hundreds); kept on, the
	// probe and the worker need 2. Under a 1-CPU throttled container one
	// extra dial was seen (1518 requests over 3 connections, cause not
	// pinned), so allow a few: the point is reuse, not the exact count.
	if fr.Metrics.TotalRequests < 10 || conns.Load() > 4 {
		t.Fatalf("explicit options lost: %d requests over %d connections", fr.Metrics.TotalRequests, conns.Load())
	}

	cfg.Connection = nil
	cfg.TLS = &models.TLSOptions{CAFile: "ca.pem"}
	e := NewEngine("f", cfg, testLimits())
	if err := e.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "brench CLI only") {
		t.Fatalf("engine read a file path: %v", err)
	}
}
