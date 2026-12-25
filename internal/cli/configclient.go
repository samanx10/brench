package cli

import (
	"fmt"
	"maps"
	"os"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// withConfigClient returns o with the tls, http and connection values of
// cfg (from a config file) filled in for every flag the command line did
// not set: flags override file values, field by field. resolve and
// connectTo entries from the file come first, so a flag for the same
// host:port wins. A flag that contradicts a file value (-k against
// tls.caFile, --disable-keepalive against connection.maxConns) drops the
// file value instead of failing.
func (o runOptions) withConfigClient(cfg models.TestConfig) runOptions {
	if !loadtest.HasClientOptions(cfg) {
		return o
	}
	o.set = maps.Clone(o.set)
	if o.set == nil {
		o.set = map[string]bool{}
	}
	mark := func(name string) { o.set[name] = true }
	if t := cfg.TLS; t != nil {
		if t.Insecure && !o.set["insecure"] && !o.set["cacert"] {
			o.insecure = true
			mark("insecure")
		}
		if !o.insecure {
			if t.CAFile != "" && !o.set["cacert"] {
				o.caCert = append(stringList{t.CAFile}, o.caCert...)
				mark("cacert")
			}
			if t.CAPEM != "" && !o.set["cacert"] {
				o.caPEM = t.CAPEM
			}
		}
		if t.CertFile != "" && !o.set["cert"] && !o.set["key"] {
			o.cert, o.key = t.CertFile, t.KeyFile
			mark("cert")
		}
		if t.SNI != "" && !o.set["sni"] {
			o.sni = t.SNI
			mark("sni")
		}
		if t.MinVersion != "" && !o.set["tls-min"] {
			o.tlsMin = t.MinVersion
			mark("tls-min")
		}
	}
	if h := cfg.HTTP; h != nil && !o.set["http1"] && !o.set["http2"] {
		switch v, _ := loadtest.HTTPVersionOf(h.Version); v {
		case loadtest.HTTPVersion1:
			o.http1 = true
			mark("http1")
		case loadtest.HTTPVersion2:
			o.http2 = true
			mark("http2")
		}
	}
	if n := cfg.Connection; n != nil {
		if n.Proxy != "" && !o.set["proxy"] {
			o.proxy = n.Proxy
			mark("proxy")
		}
		if len(n.Resolve) > 0 {
			o.resolve = append(append(stringList{}, n.Resolve...), o.resolve...)
			mark("resolve")
		}
		if len(n.ConnectTo) > 0 {
			o.connectTo = append(append(stringList{}, n.ConnectTo...), o.connectTo...)
			mark("connect-to")
		}
		if n.ConnectTimeoutMs > 0 && !o.set["connect-timeout"] {
			o.connectTimeout.d = time.Duration(n.ConnectTimeoutMs) * time.Millisecond
			mark("connect-timeout")
		}
		if n.MaxConns > 0 && !o.set["max-conns"] && !o.disableKeepAlive {
			o.maxConns = n.MaxConns
			mark("max-conns")
		}
		if n.DisableKeepAlive && !o.set["disable-keepalive"] && !o.set["max-conns"] {
			o.disableKeepAlive = true
			mark("disable-keepalive")
		}
	}
	return o
}

// inlineClientFiles prepares cfg for distributed agents, which never read a
// path sent over the network: tls.caFile is read here and travels as
// tls.caPem. Client keys (tls.certFile/keyFile) and a proxy stay on this
// machine; loadtest.CheckRemoteConfig then refuses them.
func inlineClientFiles(cfg models.TestConfig) (models.TestConfig, error) {
	if cfg.TLS == nil || cfg.TLS.CAFile == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(cfg.TLS.CAFile)
	if err != nil {
		return cfg, fmt.Errorf("tls.caFile: %w", err)
	}
	t := *cfg.TLS
	if t.CAPEM != "" {
		t.CAPEM += "\n"
	}
	t.CAPEM += string(data)
	t.CAFile = ""
	cfg.TLS = &t
	return cfg, nil
}

// clientFlags are the TLS, HTTP and connection flags (transportFlags
// without --seed and -n).
var clientFlags = []string{"cacert", "cert", "key", "insecure", "sni", "tls-min", "http1", "http2", "proxy", "resolve", "connect-to", "connect-timeout", "max-conns", "disable-keepalive"}

// withClientFlags writes the TLS, HTTP and connection flags into cfg's tls,
// http and connection sections, for distributed agents (which take them
// only from the config). Flags win over the file per field, as in a local
// run (withConfigClient). --cacert files are read here and travel as
// tls.caPem; --cert/--key and --proxy are kept as paths and URLs so
// loadtest.CheckRemoteConfig refuses them with the same message as a file.
func (o runOptions) withClientFlags(cfg models.TestConfig) (models.TestConfig, error) {
	given := false
	for _, n := range clientFlags {
		given = given || o.set[n]
	}
	if !given {
		return cfg, nil
	}
	m := o.withConfigClient(cfg)
	if m.http1 && m.http2 {
		return cfg, usagef("--http1 and --http2 force opposite protocols: pick one")
	}
	if m.insecure && o.set["cacert"] {
		return cfg, usagef("--insecure skips certificate checks, so --cacert has no effect: drop one")
	}
	t := models.TLSOptions{Insecure: m.insecure, SNI: m.sni, MinVersion: m.tlsMin, CertFile: m.cert, KeyFile: m.key}
	if !m.insecure {
		t.CAPEM = m.caPEM
		for _, p := range m.caCert {
			data, err := os.ReadFile(p)
			if err != nil {
				return cfg, usagef("--cacert %s: %v", p, err)
			}
			if t.CAPEM != "" && !strings.HasSuffix(t.CAPEM, "\n") {
				t.CAPEM += "\n"
			}
			t.CAPEM += string(data)
		}
	}
	cfg.TLS = nil
	if t != (models.TLSOptions{}) {
		cfg.TLS = &t
	}
	cfg.HTTP = nil
	switch {
	case m.http1:
		cfg.HTTP = &models.HTTPOptions{Version: "1.1"}
	case m.http2:
		cfg.HTTP = &models.HTTPOptions{Version: "2"}
	}
	n := models.ConnectionOptions{Proxy: m.proxy, Resolve: m.resolve, ConnectTo: m.connectTo, MaxConns: m.maxConns, DisableKeepAlive: m.disableKeepAlive}
	if d := m.connectTimeout.d; d > 0 {
		n.ConnectTimeoutMs = int(max(d.Milliseconds(), 1))
	}
	cfg.Connection = nil
	if n.Proxy != "" || len(n.Resolve) > 0 || len(n.ConnectTo) > 0 || n.ConnectTimeoutMs > 0 || n.MaxConns > 0 || n.DisableKeepAlive {
		cfg.Connection = &n
	}
	return cfg, nil
}
