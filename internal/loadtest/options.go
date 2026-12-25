package loadtest

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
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

// apply sets the options on the run's net/http transport.
func (o TransportOptions) apply(t *http.Transport) {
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
	switch {
	case o.Proxy != nil:
		t.Proxy = http.ProxyURL(o.Proxy)
	case o.ProxyFromEnv:
		t.Proxy = http.ProxyFromEnvironment
	}
	if o.MaxConnsPerHost > 0 {
		t.MaxConnsPerHost = o.MaxConnsPerHost
	}
	if o.DisableKeepAlives {
		t.DisableKeepAlives = true
	}
	t.DialContext = o.wrapDial(t.DialContext)
}

// wrapDial applies ConnectTo and ConnectTimeout to a dial function (HTTP,
// WebSocket and gRPC use it). The inner function keeps the SSRF guard and
// dial pacing.
func (o TransportOptions) wrapDial(dial dialFunc) dialFunc {
	if len(o.ConnectTo) == 0 && o.ConnectTimeout <= 0 {
		return dial
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if to, ok := o.ConnectTo[addr]; ok {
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

// SetMaxRequests ends a closed-model run once n measured requests (n
// iterations of a sequence scenario) have been sent, or at the end of the
// duration, whichever comes first. The run then counts as completed and its
// measured window ends when the last of them finished. 0 = no count.
// Constant-rate runs ignore it: their count is rate x duration. Call it
// before Start.
func (e *Engine) SetMaxRequests(n int64) { e.maxRequests = n }

// SetSeed makes the per-worker random numbers (weighted step picks and
// {{.RandInt}}) repeat from run to run: worker i always draws the same
// sequence. Which worker sends which request still depends on timing.
// Call it before Start.
func (e *Engine) SetSeed(seed uint64) { e.seed, e.seeded = seed, true }

// senderRand is worker i's random source.
func (e *Engine) senderRand(i int) *rand.Rand {
	if e.seeded {
		return rand.New(rand.NewPCG(e.seed, uint64(i)))
	}
	return rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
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
