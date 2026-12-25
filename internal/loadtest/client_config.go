package loadtest

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Client options in a TestConfig: tls, http and connection (the config-file
// and API form of brench run's --cacert, -k, --sni, --tls-min, --http1/2,
// --proxy, --resolve, --connect-to, --connect-timeout, --max-conns and
// --disable-keepalive). The CLI turns them into flags (flags win); every
// other caller gets them from the engine, which builds them in Start.

// MaxCAPEMBytes caps tls.caPem.
const MaxCAPEMBytes = 64 << 10

// maxConnectTimeoutMs caps connection.connectTimeoutMs (one minute, like
// the request timeout).
const maxConnectTimeoutMs = 60_000

// TLSVersions maps the accepted tls.minVersion (and --tls-min) values.
var TLSVersions = map[string]uint16{"1.0": tls.VersionTLS10, "1.1": tls.VersionTLS11, "1.2": tls.VersionTLS12, "1.3": tls.VersionTLS13}

// HasClientOptions reports whether c sets tls, http or connection options.
func HasClientOptions(c models.TestConfig) bool {
	return c.TLS != nil || c.HTTP != nil || c.Connection != nil
}

// HTTPVersionOf maps http.version to a TransportOptions.HTTPVersion.
func HTTPVersionOf(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "auto":
		return HTTPVersionAuto, nil
	case "1.1", "1", "http1", "http/1.1", "h1":
		return HTTPVersion1, nil
	case "2", "2.0", "http2", "http/2", "h2":
		return HTTPVersion2, nil
	}
	return "", fmt.Errorf("http.version %q: use auto, 1.1 or 2", v)
}

// ParseResolve reads a "host:port:address" entry (curl --resolve; the
// address may be [v6]) and returns the dial mapping.
func ParseResolve(r string) (from, to string, err error) {
	host, rest, ok1 := strings.Cut(r, ":")
	port, addr, ok2 := strings.Cut(rest, ":")
	addr = strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]")
	if !ok1 || !ok2 || host == "" || addr == "" || !validPort(port) {
		return "", "", fmt.Errorf("resolve wants host:port:address, for example api.example.com:443:203.0.113.7; got %q", r)
	}
	if net.ParseIP(addr) == nil {
		return "", "", fmt.Errorf("resolve %q: %q is not an IP address (use connectTo to send a host's connections to another name)", r, addr)
	}
	return net.JoinHostPort(host, port), net.JoinHostPort(addr, port), nil
}

// ParseConnectTo reads a "host:port:host2:port2" entry (curl --connect-to;
// an empty host2 keeps the host).
func ParseConnectTo(c string) (from, to string, err error) {
	parts := strings.Split(c, ":")
	if len(parts) != 4 || parts[0] == "" || !validPort(parts[1]) || !validPort(parts[3]) {
		return "", "", fmt.Errorf("connectTo wants host:port:host2:port2, for example api.example.com:443:203.0.113.7:8443; got %q", c)
	}
	h := parts[2]
	if h == "" {
		h = parts[0]
	}
	return net.JoinHostPort(parts[0], parts[1]), net.JoinHostPort(h, parts[3]), nil
}

func validPort(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0 && n < 65536
}

// ParseProxy reads connection.proxy (or --proxy): a URL with an http,
// https or socks5 scheme ("host:port" means http://), or "env".
func ParseProxy(p string) (u *url.URL, fromEnv bool, err error) {
	p = strings.TrimSpace(p)
	switch {
	case strings.EqualFold(p, "env"):
		return nil, true, nil
	case p == "":
		return nil, false, errors.New("proxy needs a URL (http://host:port) or env")
	}
	if !strings.Contains(p, "://") {
		p = "http://" + p
	}
	u, err = url.Parse(p)
	if err != nil || u.Host == "" {
		return nil, false, fmt.Errorf("proxy %q is not a URL; try http://127.0.0.1:3128", RedactURL(p))
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, false, fmt.Errorf("proxy scheme %q: use http://, https:// or socks5://", u.Scheme)
	}
	return u, false, nil
}

// validateClientOptions checks tls, http and connection (ValidateConfig).
// Resolve and connectTo destinations follow the private-address rule.
func validateClientOptions(c models.TestConfig, allowPrivate bool) error {
	proto := c.Protocol == models.ProtocolWebSocket || c.Protocol == models.ProtocolGRPC
	if t := c.TLS; t != nil {
		if c.Protocol == models.ProtocolGRPC && c.GRPC != nil && c.GRPC.Plaintext {
			return errors.New("tls: grpc.plaintext turns TLS off, so the tls options have nothing to do: drop one")
		}
		if t.MinVersion != "" {
			if _, ok := TLSVersions[strings.TrimPrefix(strings.ToLower(t.MinVersion), "tls")]; !ok {
				return fmt.Errorf("tls.minVersion must be 1.0, 1.1, 1.2 or 1.3, got %q (--tls-min)", t.MinVersion)
			}
		}
		if len(t.CAPEM) > MaxCAPEMBytes {
			return fmt.Errorf("tls.caPem is %d bytes, over the %d-byte limit", len(t.CAPEM), MaxCAPEMBytes)
		}
		if IsRedactedCAPEM(t.CAPEM) {
			return fmt.Errorf("tls.caPem is %s: saved runs keep only the CA's size and fingerprint, not the certificate. Give the CA again (tls.caPem with the PEM text, or brench run --cacert FILE)", t.CAPEM)
		}
		if t.CAPEM != "" && !x509.NewCertPool().AppendCertsFromPEM([]byte(t.CAPEM)) {
			return errors.New("tls.caPem holds no PEM certificate (want -----BEGIN CERTIFICATE-----)")
		}
		if t.Insecure && (t.CAFile != "" || t.CAPEM != "") {
			return errors.New("tls.insecure skips certificate checks, so tls.caFile/caPem have no effect: drop one")
		}
		if t.KeyFile != "" && t.CertFile == "" {
			return errors.New("tls.keyFile needs tls.certFile (the client certificate it belongs to)")
		}
		if strings.ContainsAny(t.SNI, " /:") {
			return fmt.Errorf("tls.sni %q is not a host name (--sni)", t.SNI)
		}
	}
	if h := c.HTTP; h != nil {
		v, err := HTTPVersionOf(h.Version)
		if err != nil {
			return fmt.Errorf("%v (--http1/--http2)", err)
		}
		if proto && v != HTTPVersionAuto {
			return errors.New("http.version applies to HTTP runs only")
		}
	}
	n := c.Connection
	if n == nil {
		return nil
	}
	if proto {
		switch {
		case n.Proxy != "":
			return errors.New("connection.proxy applies to HTTP runs only")
		case n.MaxConns != 0:
			return errors.New("connection.maxConns applies to HTTP runs only")
		case n.DisableKeepAlive:
			return errors.New("connection.disableKeepAlive applies to HTTP runs only")
		}
	}
	if n.Proxy != "" {
		if _, _, err := ParseProxy(n.Proxy); err != nil {
			return fmt.Errorf("connection.%v (--proxy)", err)
		}
	}
	if n.ConnectTimeoutMs < 0 || n.ConnectTimeoutMs > maxConnectTimeoutMs {
		return fmt.Errorf("connection.connectTimeoutMs is %d: use 1 to %d milliseconds, or 0 for the default 10 s (--connect-timeout)", n.ConnectTimeoutMs, maxConnectTimeoutMs)
	}
	if n.MaxConns < 0 {
		return fmt.Errorf("connection.maxConns is %d: use 0 (no cap) or more (--max-conns)", n.MaxConns)
	}
	if n.MaxConns > 0 && n.DisableKeepAlive {
		return errors.New("connection.disableKeepAlive opens a connection per request, so connection.maxConns has nothing to reuse: drop one")
	}
	check := func(field, entry, to string) error {
		host, _, _ := net.SplitHostPort(to)
		if err := checkHost(host, allowPrivate); err != nil {
			return fmt.Errorf("connection.%s %q: %w", field, entry, err)
		}
		return nil
	}
	for _, r := range n.Resolve {
		_, to, err := ParseResolve(r)
		if err != nil {
			return fmt.Errorf("connection.%v (--resolve)", err)
		}
		if err := check("resolve", r, to); err != nil {
			return err
		}
	}
	for _, e := range n.ConnectTo {
		_, to, err := ParseConnectTo(e)
		if err != nil {
			return fmt.Errorf("connection.%v (--connect-to)", err)
		}
		if err := check("connectTo", e, to); err != nil {
			return err
		}
	}
	return nil
}

// checkRemoteClientOptions refuses the client options a remote caller may
// not set: local file paths and the operator's environment proxy
// (connection.proxy "env"). A proxy URL is allowed: the engine's proxy
// guard (proxyguard.go) resolves and checks every target on this machine
// and gives the proxy only public IP addresses, and the proxy itself must
// be a public address, unless private targets are allowed.
func checkRemoteClientOptions(c models.TestConfig) error {
	if t := c.TLS; t != nil {
		if strings.TrimSpace(t.CAFile) != "" {
			return errors.New("tls.caFile names a file on this machine and is refused from the API, MCP and agents: give the CA inline as tls.caPem, or run brench run locally")
		}
		for _, f := range []struct{ name, v string }{{"certFile", t.CertFile}, {"keyFile", t.KeyFile}} {
			if strings.TrimSpace(f.v) != "" {
				return fmt.Errorf("tls.%s names a file on this machine and is refused from the API, MCP and agents (a client key never travels): run brench run --cert locally", f.name)
			}
		}
		if len(t.CAPEM) > MaxCAPEMBytes {
			return fmt.Errorf("tls.caPem is %d bytes, over the %d-byte limit", len(t.CAPEM), MaxCAPEMBytes)
		}
	}
	if c.Connection != nil && strings.EqualFold(strings.TrimSpace(c.Connection.Proxy), "env") {
		return errors.New("connection.proxy \"env\" (this machine's HTTP_PROXY/HTTPS_PROXY) is refused from the API, MCP and agents: give the proxy URL")
	}
	return nil
}

// ClientOptionsFromConfig builds the TLS config and transport options c's
// tls, http and connection fields ask for. readFile reads tls file paths;
// with a nil readFile a path is an error. The TLS config is nil when c sets
// no TLS option.
func ClientOptionsFromConfig(c models.TestConfig, readFile func(string) ([]byte, error)) (*tls.Config, TransportOptions, error) {
	tlsCfg, err := tlsFromConfig(c, readFile)
	if err != nil {
		return nil, TransportOptions{}, err
	}
	topts, err := transportFromConfig(c)
	if err != nil {
		return nil, topts, err
	}
	return tlsCfg, topts, nil
}

func transportFromConfig(c models.TestConfig) (TransportOptions, error) {
	var topts TransportOptions
	var err error
	if c.HTTP != nil {
		if topts.HTTPVersion, err = HTTPVersionOf(c.HTTP.Version); err != nil {
			return topts, err
		}
	}
	if n := c.Connection; n != nil {
		if n.Proxy != "" {
			if topts.Proxy, topts.ProxyFromEnv, err = ParseProxy(n.Proxy); err != nil {
				return topts, fmt.Errorf("connection.%w", err)
			}
		}
		add := func(parse func(string) (string, string, error), entries []string) error {
			for _, r := range entries {
				from, to, err := parse(r)
				if err != nil {
					return fmt.Errorf("connection.%w", err)
				}
				if topts.ConnectTo == nil {
					topts.ConnectTo = map[string]string{}
				}
				topts.ConnectTo[from] = to
			}
			return nil
		}
		if err := add(ParseResolve, n.Resolve); err != nil {
			return topts, err
		}
		if err := add(ParseConnectTo, n.ConnectTo); err != nil {
			return topts, err
		}
		topts.ConnectTimeout = time.Duration(n.ConnectTimeoutMs) * time.Millisecond
		topts.MaxConnsPerHost = n.MaxConns
		topts.DisableKeepAlives = n.DisableKeepAlive
	}
	return topts, ValidateTransportOptions(topts)
}

func tlsFromConfig(c models.TestConfig, readFile func(string) ([]byte, error)) (*tls.Config, error) {
	t := c.TLS
	if t == nil {
		return nil, nil
	}
	read := func(field, path string) ([]byte, error) {
		if readFile == nil {
			return nil, fmt.Errorf("tls.%s is read by the brench CLI only: give the CA inline as tls.caPem", field)
		}
		b, err := readFile(path)
		if err != nil {
			return nil, fmt.Errorf("tls.%s: %w", field, err)
		}
		return b, nil
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if t.CAFile != "" || t.CAPEM != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if t.CAFile != "" {
			b, err := read("caFile", t.CAFile)
			if err != nil {
				return nil, err
			}
			if !pool.AppendCertsFromPEM(b) {
				return nil, fmt.Errorf("tls.caFile %s holds no PEM certificate", t.CAFile)
			}
		}
		if t.CAPEM != "" && !pool.AppendCertsFromPEM([]byte(t.CAPEM)) {
			return nil, errors.New("tls.caPem holds no PEM certificate")
		}
		cfg.RootCAs = pool
	}
	if t.CertFile != "" {
		certPEM, err := read("certFile", t.CertFile)
		if err != nil {
			return nil, err
		}
		keyPEM := certPEM
		if t.KeyFile != "" {
			if keyPEM, err = read("keyFile", t.KeyFile); err != nil {
				return nil, err
			}
		}
		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return nil, fmt.Errorf("tls.certFile/keyFile: %w", err)
		}
		cfg.Certificates = []tls.Certificate{pair}
	} else if t.KeyFile != "" {
		return nil, errors.New("tls.keyFile needs tls.certFile")
	}
	if t.Insecure || (c.GRPC != nil && c.GRPC.Insecure) {
		cfg.InsecureSkipVerify = true //nolint:gosec // explicit opt-in for self-signed test servers
	}
	cfg.ServerName = t.SNI
	if t.MinVersion != "" {
		v, ok := TLSVersions[strings.TrimPrefix(strings.ToLower(t.MinVersion), "tls")]
		if !ok {
			return nil, fmt.Errorf("tls.minVersion must be 1.0, 1.1, 1.2 or 1.3, got %q", t.MinVersion)
		}
		cfg.MinVersion = v
	}
	return cfg, nil
}

// isZero reports whether o changes nothing.
func (o TransportOptions) isZero() bool {
	return o.HTTPVersion == "" && o.Proxy == nil && !o.ProxyFromEnv && len(o.ConnectTo) == 0 &&
		o.ConnectTimeout == 0 && o.MaxConnsPerHost == 0 && !o.DisableKeepAlives
}

// applyConfigClient fills the run's TLS config and transport options from
// cfg when the caller did not set them (SetTLSConfig, SetTransportOptions:
// the CLI does, with flags merged over the config). Files are not read here.
// insecureTLS reports whether this engine skipped certificate checks on a
// TLS target (https://, wss://).
func (e *Engine) insecureTLS(cfg models.TestConfig) bool {
	if e.tlsConfig == nil || !e.tlsConfig.InsecureSkipVerify {
		return false
	}
	u := strings.ToLower(strings.TrimSpace(cfg.URL))
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "wss://")
}

func (e *Engine) applyConfigClient(cfg models.TestConfig) error {
	if !HasClientOptions(cfg) {
		return nil
	}
	if e.tlsConfig == nil {
		tlsCfg, err := tlsFromConfig(cfg, nil)
		if err != nil {
			return err
		}
		e.tlsConfig = tlsCfg
	}
	if e.transportOpts.isZero() {
		topts, err := transportFromConfig(cfg)
		if err != nil {
			return err
		}
		e.transportOpts = topts
	}
	return nil
}

// RedactClientOptions hides proxy credentials (URL userinfo), keeps only
// the base name of tls file paths, which can hold a user name (AGENTS.md
// principle 5), and replaces an inline tls.caPem (up to 64 KiB) by its size
// and fingerprint (RedactCAPEM), like a body. It copies what it changes and
// is idempotent.
func RedactClientOptions(c models.TestConfig) models.TestConfig {
	if t := c.TLS; t != nil && (t.CAFile != "" || t.CertFile != "" || t.KeyFile != "" || t.CAPEM != "") {
		cp := *t
		cp.CAFile, cp.CertFile, cp.KeyFile = baseName(cp.CAFile), baseName(cp.CertFile), baseName(cp.KeyFile)
		cp.CAPEM = RedactCAPEM(cp.CAPEM)
		c.TLS = &cp
	}
	if n := c.Connection; n != nil && n.Proxy != "" {
		cp := *n
		cp.Proxy = redactProxy(cp.Proxy)
		c.Connection = &cp
	}
	return c
}

// caPEMMarker matches what RedactCAPEM leaves: "[redacted: N bytes,
// sha256 0123456789abcdef]" (the first 8 bytes of the SHA-256 of the PEM
// text, enough to tell two CAs apart in history).
var caPEMMarker = regexp.MustCompile(`^\[redacted: \d+ bytes(, sha256 [0-9a-f]{16})?\]$`)

// RedactCAPEM returns the size and fingerprint of an inline CA in place of
// the PEM text; "" and an already redacted value are returned as they are.
func RedactCAPEM(pem string) string {
	if pem == "" || IsRedactedCAPEM(pem) {
		return pem
	}
	sum := sha256.Sum256([]byte(pem))
	return fmt.Sprintf("[redacted: %d bytes, sha256 %x]", len(pem), sum[:8])
}

// IsRedactedCAPEM reports whether s is RedactCAPEM's placeholder (a stored
// run's tls.caPem), which a rerun must not send as a certificate.
func IsRedactedCAPEM(s string) bool { return caPEMMarker.MatchString(strings.TrimSpace(s)) }

func baseName(p string) string {
	if p == "" {
		return ""
	}
	return fileName(p)
}

// redactProxy hides the userinfo of a proxy URL, with or without a scheme.
func redactProxy(p string) string {
	if strings.EqualFold(strings.TrimSpace(p), "env") {
		return p
	}
	if strings.Contains(p, "://") {
		return RedactURL(p)
	}
	return strings.TrimPrefix(RedactURL("http://"+p), "http://")
}
