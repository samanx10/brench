package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Before the load starts, brench run opens one TCP connection to each
// target host (no request is sent): a dead target, a wrong port or a host
// name that does not resolve fails in under a second with the reason,
// instead of a whole run of refused attempts and a 50-line report about
// them. --no-preflight skips it, and the early stop below.

// preflightTimeout bounds the connect check.
const preflightTimeout = 3 * time.Second

// preflightAddrs lists the host:port each request of cfg goes to, or nil
// when connecting here would not test what the run does: a proxy, a
// --connect-to or --resolve mapping, or a scheme brench does not dial
// itself.
func preflightAddrs(cfg models.TestConfig, o runOptions) []string {
	if o.set["proxy"] || len(o.resolve) > 0 || len(o.connectTo) > 0 {
		return nil
	}
	if c := cfg.Connection; c != nil && (c.Proxy != "" || len(c.Resolve) > 0 || len(c.ConnectTo) > 0) {
		return nil
	}
	urls := []string{cfg.URL}
	if s := cfg.Scenario; s != nil && len(s.Steps) > 0 {
		urls = urls[:0]
		for _, st := range s.Steps {
			u := st.URL
			if u == "" {
				u = cfg.URL
			}
			urls = append(urls, u)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range urls {
		addr := hostPortOf(raw)
		if addr == "" || seen[addr] {
			continue
		}
		seen[addr] = true
		out = append(out, addr)
	}
	return out
}

// hostPortOf is the host:port a URL connects to, or "" when it cannot tell
// (an unknown scheme). Templates only come after the host (checkURLTemplate).
func hostPortOf(raw string) string {
	if i := strings.Index(raw, "{{"); i >= 0 {
		raw = raw[:i]
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "http", "ws":
			port = "80"
		case "https", "wss":
			port = "443"
		default:
			return ""
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// preflightCheck runs the connect check for every config (vs and gate
// check both targets) and prints the refusal the way run does. False means
// stop with ExitRunFailed: nothing was sent.
func (a *App) preflightCheck(o runOptions, limits models.Limits, cfgs ...models.TestConfig) bool {
	if o.noPreflight {
		return true
	}
	var addrs []string
	seen := map[string]bool{}
	for _, c := range cfgs {
		for _, ad := range preflightAddrs(c, o) {
			if !seen[ad] {
				seen[ad] = true
				addrs = append(addrs, ad)
			}
		}
	}
	if err := preflight(context.Background(), addrs, limits, a.preflightDial); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		a.printWrapped(a.stderr, preflightHint(err)+" Nothing was sent. (--no-preflight skips this check)")
		return false
	}
	return true
}

// preflightError is a target that could not be reached before the run.
type preflightError struct {
	addr string
	err  error
}

func (e preflightError) Error() string {
	return fmt.Sprintf("cannot connect to %s: %s", e.addr, plainNetError(e.err))
}

// preflight dials each address once. It refuses private addresses the way
// the engine's dialer does, so it never reaches further than the run would.
func preflight(ctx context.Context, addrs []string, limits models.Limits, dial func(ctx context.Context, addr string, limits models.Limits) error) error {
	if dial == nil {
		dial = dialOnce
	}
	for _, a := range addrs {
		if err := dial(ctx, a, limits); err != nil {
			if errors.Is(err, errDoctorPrivate) {
				continue // the engine's own check reports it, with the --allow-private hint
			}
			return preflightError{addr: a, err: err}
		}
	}
	return nil
}

func dialOnce(ctx context.Context, addr string, limits models.Limits) error {
	d := net.Dialer{Timeout: preflightTimeout}
	if !limits.AllowPrivate {
		d.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip != nil && loadtest.BlockedIP(ip, limits) {
				return errDoctorPrivate
			}
			return nil
		}
	}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return c.Close()
}

// preflightHint is what to do after a failed connect check.
func preflightHint(err error) string {
	var pe preflightError
	if !errors.As(err, &pe) {
		return ""
	}
	var dnsErr *net.DNSError
	switch s := pe.err.Error(); {
	case errors.As(pe.err, &dnsErr):
		return "Check the host name."
	case strings.Contains(s, "refused"):
		return "Is the server running, and on port " + portOf(pe.addr) + "?"
	case strings.Contains(s, "timeout") || strings.Contains(s, "timed out"):
		return "Check the address, and that no firewall or VPN is in the way."
	}
	return "Check the host and port."
}

func portOf(addr string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return p
}

// Early stop: a target that dies at the start, or that the connect check
// did not cover, would still be hammered for the whole -d. When the first
// earlyStopAfter of measuring are all connection errors (refused, DNS, TLS,
// reset: nothing reached the server's HTTP layer), the run stops and the
// report covers the part that ran.
const earlyStopAfter = 3 * time.Second

// connectionErrorKinds are the error kinds that mean no response could
// have come: the target is not there.
func isConnectionError(kind string) bool {
	switch {
	case kind == "connection refused", kind == "DNS failure", kind == "TLS failure", kind == "connection reset",
		strings.HasPrefix(kind, "blocked"),
		strings.Contains(kind, "HTTP response to HTTPS client"):
		return true
	}
	return false
}

// deadTarget reports whether a live snapshot shows nothing but connection
// errors for at least earlyStopAfter of measuring, and names the top one.
func deadTarget(s models.MetricsSnapshot) (string, bool) {
	if s.Phase == "warmup" || s.ElapsedSeconds < earlyStopAfter.Seconds() || s.TotalRequests == 0 || s.FailedRequests < s.TotalRequests {
		return "", false
	}
	for code, n := range s.StatusCodes {
		if code != 0 && n > 0 {
			return "", false
		}
	}
	var conn int64
	top, topN := "", int64(-1)
	for k, n := range s.Errors {
		if !isConnectionError(k) {
			return "", false
		}
		conn += n
		if n > topN || (n == topN && k < top) {
			top, topN = k, n
		}
	}
	if conn < s.TotalRequests {
		return "", false
	}
	return top, true
}
