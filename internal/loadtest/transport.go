package loadtest

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// newHTTPClient builds the client every sender shares.
//
// conns is the expected peak concurrency; the idle pool is sized to it so
// keep-alive connections are reused instead of re-dialled. Compression is off:
// a load tool should measure the bytes the server sends, not Go's gzip.
func newHTTPClient(cfg models.TestConfig, limits models.Limits, conns int, tlsCfg *tls.Config) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if !limits.AllowPrivate {
		// Check the address actually being connected to. Control runs after
		// DNS resolution for every connection attempt (each address tried by
		// happy eyeballs, every redirect hop), with the IP the socket is about
		// to connect to. That makes it the SSRF guard that also covers names,
		// DNS rebinding and lookups that failed during validation: validation
		// looked the name up once, only this sees what the dialer really uses.
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip != nil && isPrivateIP(ip) {
				return errPrivateAddress
			}
			return nil
		}
	}
	if tlsCfg == nil {
		tlsCfg = &tls.Config{}
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	transport := &http.Transport{
		Proxy:                 nil, // never route a benchmark through an ambient proxy
		DialContext:           dialer.DialContext,
		MaxIdleConns:          conns + 100,
		MaxIdleConnsPerHost:   conns,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		TLSClientConfig:       tlsCfg,
		ForceAttemptHTTP2:     true,
		DisableCompression:    true,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			return checkRedirectTarget(req.URL, limits.AllowPrivate)
		},
	}
}

// checkRedirectTarget rejects redirects to other schemes and, unless private
// targets are allowed, to names or literal IPs that are obviously private.
// Names that resolve to private addresses are caught by the dialer.
func checkRedirectTarget(u *url.URL, allowPrivate bool) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("redirect to %s:// refused", u.Scheme)
	}
	if allowPrivate {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); (ip != nil && isPrivateIP(ip)) || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errPrivateAddress
	}
	return nil
}
