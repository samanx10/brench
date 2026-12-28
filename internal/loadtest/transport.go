package loadtest

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"syscall"
	"time"

	"github.com/samanx10/brench/internal/hostlist"
	"github.com/samanx10/brench/internal/models"
	"golang.org/x/time/rate"
)

// DefaultDialRate and DefaultDialBurst pace new connections.
//
// When the target or the generator stalls, a constant-rate run's queued
// slots all need a connection at once and the pool grows by hundreds of
// dials in a few milliseconds (a closed run with many workers does the same
// at start). Each dial completes in the kernel and waits in the target's
// accept queue until the server calls accept. On Windows a Go listener's
// queue holds 200 connections and the kernel refuses the rest with a reset
// (measured: 300 simultaneous dials to a listener that is not accepting give
// 200 connected and 100 "connection refused"; Linux and macOS drop the SYN
// and the client retries a second later). The storm is made by the load
// generator, not by the users it models, so brench paces it: a burst of 50
// new connections, then 500 per second. That keeps the queue under 200 for
// an accept stall of up to 0.3 s and still opens 1000 connections in under
// 2 s. Keep-alive reuse means a steady run dials rarely, so this only shapes
// ramp-up and recovery. The wait happens inside the request, so it counts in
// latency and service time, never hidden; --max-dials-per-sec changes it.
//
// The default applies only where the load generator runs on Windows (see
// DefaultDialPacing): the refusals come from a Windows listener, which in
// practice means a target on the same machine. Re-measured on Linux
// (golang:1.27.5 container, somaxconn 4096 and 128, cold scripts/target,
// 7 interleaved pairs each of -c 1000, 1000 req/s and 1000 req/s through
// 500 ms stalls): no refused or failed request with or without pacing, no
// SYN-retry second in the connect times, and pacing made a closed -c 1000
// run share 50-120 connections instead of 450-760, so the server saw far
// less concurrency than asked for. docs/performance.md has the numbers.
const (
	DefaultDialRate  = 500
	DefaultDialBurst = 50
)

// DefaultDialPacing reports whether new connections are paced when neither
// --max-dials-per-sec nor maxDialsPerSec sets a rate: on Windows only.
func DefaultDialPacing() bool { return defaultDialPacing(runtime.GOOS) }

func defaultDialPacing(goos string) bool { return goos == "windows" }

// newHTTPClient builds the client every sender shares.
//
// conns is the expected peak concurrency; the idle pool is sized to it so
// keep-alive connections are reused instead of re-dialled. Compression is off:
// a load tool should measure the bytes the server sends, not Go's gzip.
// dialRate paces new connections (0 = the platform default, see
// DefaultDialPacing; < 0 = unlimited).
func newHTTPClient(cfg models.TestConfig, limits models.Limits, conns int, tlsCfg *tls.Config, dialRate int) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if pol := policyOf(limits); !pol.open() {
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
			if ip := net.ParseIP(host); ip != nil && pol.blockedIP(ip) {
				return errPrivateAddress
			}
			return nil
		}
	}
	if tlsCfg == nil {
		tlsCfg = &tls.Config{}
	} else {
		// net/http adds its ALPN list to the transport's config in place:
		// never share a caller's config between runs.
		tlsCfg = tlsCfg.Clone()
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	dial := dialer.DialContext
	if dialRate == 0 {
		dialRate = -1
		if DefaultDialPacing() {
			dialRate = DefaultDialRate
		}
	}
	if dialRate > 0 {
		lim := rate.NewLimiter(rate.Limit(dialRate), min(DefaultDialBurst, dialRate))
		dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if err := lim.Wait(ctx); err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, addr)
		}
	}
	transport := &http.Transport{
		Proxy:                 nil, // never route a benchmark through an ambient proxy
		DialContext:           dial,
		MaxIdleConns:          conns + 100,
		MaxIdleConnsPerHost:   conns,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		TLSClientConfig:       tlsCfg,
		ForceAttemptHTTP2:     true,
		DisableCompression:    true,
	}
	envHosts := envHostsOf(limits)
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			if err := checkRedirectTarget(req.URL, policyOf(limits)); err != nil {
				return err
			}
			if envHosts != nil && !envHosts.AllowsURL(req.URL) {
				return fmt.Errorf("redirect to %s refused: the request carries ${env:NAME} values and that host is not in --env-hosts", hostlist.HostPort(req.URL.Hostname(), req.URL.Port()))
			}
			redirectCookies(req)
			return nil
		},
	}
}

// envHostsOf is limits.EnvHosts parsed, or nil when it is unset. An entry
// that does not parse (the server parsed them already) allows nothing.
func envHostsOf(limits models.Limits) *hostlist.List {
	if limits.EnvHosts == "" {
		return nil
	}
	l, err := hostlist.Parse(limits.EnvHosts)
	if err != nil || l.Len() == 0 {
		return &hostlist.List{}
	}
	return l
}

// jarKey carries the sender of a request in its context, so a redirect can
// reach the sender's cookie jar. The client is shared by every sender, so it
// has no jar of its own.
type jarKey struct{}

// redirectCookies gives the scenario cookie jar the cookies a redirect
// response set (a login that answers 303 with Set-Cookie) and sends the jar's
// cookies for the new URL, as a browser does. net/http has already copied the
// first request's Cookie header (same host) or dropped it (another host);
// that copy is replaced by what the jar holds now.
func redirectCookies(req *http.Request) {
	s, _ := req.Context().Value(jarKey{}).(*sender)
	if s == nil || s.jar == nil {
		return
	}
	if r := req.Response; r != nil && r.Request != nil {
		if rc := r.Cookies(); len(rc) > 0 {
			s.storeCookies(r.Request.URL, rc)
		}
	}
	req.Header.Del("Cookie")
	for _, c := range s.jar.Cookies(req.URL) {
		req.AddCookie(c)
	}
}

// checkRedirectTarget rejects redirects to other schemes and, unless private
// targets are allowed, to names or literal IPs that are obviously private.
// Names that resolve to private addresses are caught by the dialer.
func checkRedirectTarget(u *url.URL, p addrPolicy) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("redirect to %s:// refused", u.Scheme)
	}
	if p.blockedLiteral(u.Hostname()) {
		return errPrivateAddress
	}
	return nil
}
