package loadtest

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/clock"
)

// HTTP versions TransportOptions.HTTPVersion can force.
const (
	HTTPVersionAuto = ""      // HTTP/2 when TLS negotiates it, else HTTP/1.1
	HTTPVersion1    = "http1" // HTTP/1.1 only (no h2 in ALPN)
	HTTPVersion2    = "http2" // HTTP/2 only: h2 over TLS, h2c with prior knowledge over http://
)

// TransportOptions are connection settings that come from the command line
// rather than from a TestConfig: they name local files (CA, client cert),
// local network details (a proxy, an address override) or change which
// client sends a request. The zero value changes nothing.
type TransportOptions struct {
	// HTTPVersion forces a protocol (HTTPVersion1 or HTTPVersion2).
	HTTPVersion string
	// Proxy sends HTTP requests through this proxy. ProxyFromEnv uses
	// HTTP_PROXY, HTTPS_PROXY and NO_PROXY instead. Without either, brench
	// never uses a proxy (an ambient one would change what is measured).
	Proxy        *url.URL
	ProxyFromEnv bool
	// ConnectTo maps "host:port" (as in the URL) to the "host:port" really
	// dialled, like curl --resolve and --connect-to. The URL, Host header,
	// TLS server name and certificate check keep the original host. The SSRF
	// guard checks the address actually dialled.
	ConnectTo map[string]string
	// ConnectTimeout bounds each TCP connect (default 10s).
	ConnectTimeout time.Duration
	// MaxConnsPerHost caps connections per host, idle and active (0 = no cap
	// beyond the workers). Requests wait for a free connection; the wait
	// counts in latency.
	MaxConnsPerHost int
	// DisableKeepAlives opens a new connection for every request.
	DisableKeepAlives bool
}

// directH1 reports whether requests may take brench's direct HTTP/1.1 path
// with these options. A proxy, HTTP/2, a connection cap or disabled
// keep-alive are net/http features the direct path does not have.
func (o TransportOptions) directH1() bool {
	return o.Proxy == nil && !o.ProxyFromEnv && o.HTTPVersion != HTTPVersion2 &&
		o.MaxConnsPerHost == 0 && !o.DisableKeepAlives
}

// apply sets the options on the run's net/http transport and returns the
// round tripper the run's client sends through: t itself, or, for a proxy
// URL while private targets are blocked, t behind the proxy guard
// (proxyguard.go), which resolves and checks every target here and gives
// the proxy only IP addresses.
func (o TransportOptions) apply(t *http.Transport, allowPrivate bool) http.RoundTripper {
	switch o.HTTPVersion {
	case HTTPVersion1:
		p := new(http.Protocols)
		p.SetHTTP1(true)
		t.Protocols = p
		t.ForceAttemptHTTP2 = false
	case HTTPVersion2:
		p := new(http.Protocols)
		p.SetHTTP2(true)
		p.SetUnencryptedHTTP2(true)
		t.Protocols = p
	}
	if o.MaxConnsPerHost > 0 {
		t.MaxConnsPerHost = o.MaxConnsPerHost
	}
	if o.DisableKeepAlives {
		t.DisableKeepAlives = true
	}
	if o.Proxy != nil && !allowPrivate {
		g := newProxyGuard(o.Proxy, t.DialContext, o.ConnectTo, t.TLSClientConfig)
		t.Proxy = g.proxyFor
		// connectTo is applied by the guard to the target, never to the proxy.
		t.DialContext = TransportOptions{ConnectTimeout: o.ConnectTimeout}.wrapDial(g.dialContext)
		return &guardedRoundTripper{g: g, next: t}
	}
	switch {
	case o.Proxy != nil:
		t.Proxy = http.ProxyURL(o.Proxy)
	case o.ProxyFromEnv:
		t.Proxy = http.ProxyFromEnvironment
	}
	t.DialContext = o.wrapDial(t.DialContext)
	return t
}

// wrapDial applies ConnectTo and ConnectTimeout to a dial function (HTTP,
// WebSocket and gRPC use it). The inner function keeps the SSRF guard and
// dial pacing.
func (o TransportOptions) wrapDial(dial dialFunc) dialFunc {
	if len(o.ConnectTo) == 0 && o.ConnectTimeout <= 0 {
		return dial
	}
	// Host names match case-insensitively: net/http dials the URL's host as
	// written (http://API.example.com/ dials "API.example.com:80").
	connectTo := make(map[string]string, len(o.ConnectTo))
	for from, to := range o.ConnectTo {
		connectTo[strings.ToLower(from)] = to
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if to, ok := connectTo[strings.ToLower(addr)]; ok {
			addr = to
		}
		if o.ConnectTimeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, o.ConnectTimeout)
			defer cancel()
		}
		return dial(ctx, network, addr)
	}
}

// SetTransportOptions sets connection options for the run (see
// TransportOptions). Call it before Start.
func (e *Engine) SetTransportOptions(o TransportOptions) { e.transportOpts = o }

// SetMaxRequests ends a run after n measured requests (n iterations of a
// sequence scenario), or at the end of the duration, whichever comes first.
// A closed-model run stops once n have been sent and its measured window
// ends when the last of them finished. A constant-rate run schedules
// exactly n measured slots and its measured window ends when slot n+1
// would have been due, so a count that is not a multiple of the rate ends
// in a partial last second: throughput stays the rate, and a slot of the n
// that could not be sent in time is dropped as usual. The run counts as
// completed either way. 0 = no count. Call it before Start.
func (e *Engine) SetMaxRequests(n int64) { e.maxRequests = n }

// SetSeed makes the per-worker random numbers (weighted step picks,
// {{.RandInt}} and the template functions randInt, randString, uuid and
// randItem) repeat from run to run: worker i always draws the same
// sequence, and different workers draw independent ones. Which worker sends
// which request still depends on timing. The seed is recorded in the
// result (environment.seed). Call it before Start.
func (e *Engine) SetSeed(seed uint64) { e.seed, e.seeded = seed, true }

// SetShare makes this engine share index (0-based) of of engines that run
// the same staged config at the same time (distributed agents): it sends
// the schedule's slots index, index+of, index+2*of, ... (rate stages) or
// runs its workers index, index+of, ... (worker stages), so the engines'
// load together is exactly the config's schedule. of <= 1 = the whole
// schedule. Call it before Start.
func (e *Engine) SetShare(index, of int) {
	if of > 1 && index >= 0 && index < of {
		e.shareIdx, e.shareOf = index, of
	}
}

// senderRand is worker i's random source.
func (e *Engine) senderRand(i int) *rand.Rand {
	if e.seeded {
		return rand.New(rand.NewPCG(e.seed, uint64(i)))
	}
	return rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
}

// SetDataSets gives the run the data files brench run loaded on this
// machine (LoadDataSets). Without it a config that names a data file fails
// to start: the serve API, MCP and agents never read one. Call it before
// Start.
func (e *Engine) SetDataSets(sets DataSets) { e.dataSets = sets }

// dataExhausted ends the run because d ran out of rows: workers stop taking
// iterations, requests in flight finish, and the measured window ends now.
func (e *Engine) dataExhausted(d *dataSource) {
	if e.dataOut.Swap(true) {
		return
	}
	now := clock.Now()
	e.mu.Lock()
	e.dataOutAt = now
	e.dataWhich = d.set.name
	e.mu.Unlock()
}

// claimRequest takes one request from the -n budget; false once it is spent.
func (e *Engine) claimRequest() bool {
	if e.maxRequests <= 0 {
		return true
	}
	return e.requestBudget.Add(1) <= e.maxRequests
}

// countReached reports whether the -n budget has been used up.
func (e *Engine) countReached() bool {
	return e.maxRequests > 0 && e.requestBudget.Load() >= e.maxRequests
}

// checkPrivate refuses a --resolve/--connect-to address that is a private
// IP or a localhost name unless private targets are allowed: the dialer
// would refuse every connection, and the run would only measure refusals.
func (o TransportOptions) checkPrivate(allowPrivate bool) error {
	if allowPrivate {
		return nil
	}
	if o.Proxy != nil {
		// The dialer connects to the proxy, so a local proxy (mitmproxy on
		// 127.0.0.1:8080) would fail every request as "blocked".
		h := strings.ToLower(o.Proxy.Hostname())
		if ip := net.ParseIP(h); (ip != nil && isPrivateIP(ip)) || h == "localhost" || strings.HasSuffix(h, ".localhost") {
			return &privateTargetError{host: "the proxy " + o.Proxy.Host}
		}
	}
	for from, to := range o.ConnectTo {
		host, _, err := net.SplitHostPort(to)
		if err != nil {
			continue
		}
		l := strings.ToLower(host)
		if ip := net.ParseIP(host); (ip != nil && isPrivateIP(ip)) || l == "localhost" || strings.HasSuffix(l, ".localhost") {
			return &privateTargetError{host: from + " (--resolve/--connect-to)", ip: host}
		}
	}
	return nil
}

// ValidateTransportOptions reports options that cannot work together.
func ValidateTransportOptions(o TransportOptions) error {
	switch o.HTTPVersion {
	case HTTPVersionAuto, HTTPVersion1, HTTPVersion2:
	default:
		return fmt.Errorf("unknown HTTP version %q (want %s or %s)", o.HTTPVersion, HTTPVersion1, HTTPVersion2)
	}
	if o.Proxy != nil && o.ProxyFromEnv {
		return fmt.Errorf("give a proxy URL or use the environment's proxy, not both")
	}
	if o.MaxConnsPerHost < 0 {
		return fmt.Errorf("max connections must be 0 (no cap) or more")
	}
	return nil
}

// noteCountDone records that a counted request finished after the budget was
// spent; the latest such time ends the measured window.
func (e *Engine) noteCountDone() {
	now := clock.Now()
	e.mu.Lock()
	if now.After(e.countDoneAt) {
		e.countDoneAt = now
	}
	e.mu.Unlock()
}
