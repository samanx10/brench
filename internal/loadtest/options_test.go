package loadtest

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func runWithOptions(t *testing.T, cfg models.TestConfig, setup func(e *Engine)) (models.FinalResult, *Engine) {
	t.Helper()
	e := NewEngine("opts", cfg, testLimits())
	setup(e)
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitDone(t, e, time.Duration(cfg.WarmupSeconds+cfg.DurationSeconds+cfg.TimeoutSeconds+5)*time.Second)
	return e.FinalResult(), e
}

// -n: a closed run stops after exactly n measured requests, counts as
// completed, and its measured window ends with the last of them (so
// throughput is n over that time, not over the whole duration).
func TestMaxRequestsClosed(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(2 * time.Millisecond)
	}))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 30, Workers: 4, TimeoutSeconds: 5}
	start := time.Now()
	fr, _ := runWithOptions(t, cfg, func(e *Engine) { e.SetMaxRequests(50) })
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("run took %v: -n did not end it", took)
	}
	if fr.Metrics.TotalRequests != 50 || hits.Load() != 50 {
		t.Fatalf("requests = %d (server saw %d), want 50", fr.Metrics.TotalRequests, hits.Load())
	}
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status = %s, want completed", fr.Test.Status)
	}
	if fr.DurationSec >= 30 || fr.DurationSec <= 0 {
		t.Fatalf("durationSec = %v, want the time the 50 requests took", fr.DurationSec)
	}
	// durationSec is rounded to the millisecond and the window here is
	// only tens of ms, so allow for half a millisecond of rounding.
	if fr.Throughput < 50/(fr.DurationSec+0.0005)*0.99 {
		t.Fatalf("throughput %v over %vs, want about %v", fr.Throughput, fr.DurationSec, 50/fr.DurationSec)
	}
}

// --seed: worker i draws the same sequence every run.
func TestSeedRepeats(t *testing.T) {
	a, b := NewEngine("a", models.TestConfig{}, testLimits()), NewEngine("b", models.TestConfig{}, testLimits())
	a.SetSeed(42)
	b.SetSeed(42)
	ra, rb := a.senderRand(3), b.senderRand(3)
	for range 20 {
		if ra.Uint64() != rb.Uint64() {
			t.Fatal("same seed and worker gave different numbers")
		}
	}
	if a.senderRand(1).Uint64() == a.senderRand(2).Uint64() {
		t.Fatal("workers 1 and 2 share a sequence")
	}
}

func TestForceHTTPVersion(t *testing.T) {
	cfg := func(u string) models.TestConfig {
		return models.TestConfig{URL: u, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5}
	}
	t.Run("http1 on an h2 server", func(t *testing.T) {
		srv, _, protos := tlsServer(t, true, 0)
		fr, _ := runWithOptions(t, cfg(srv.URL), func(e *Engine) {
			e.SetTLSConfig(trustServer(srv))
			e.SetTransportOptions(TransportOptions{HTTPVersion: HTTPVersion1})
		})
		got := protoCounts(protos)
		if fr.Metrics.TotalRequests == 0 || got["HTTP/2.0"] != 0 || got["HTTP/1.1"] == 0 {
			t.Fatalf("protocols = %v, want HTTP/1.1 only", got)
		}
	})
	t.Run("http2 over TLS", func(t *testing.T) {
		srv, _, protos := tlsServer(t, true, 0)
		runWithOptions(t, cfg(srv.URL), func(e *Engine) {
			e.SetTLSConfig(trustServer(srv))
			e.SetTransportOptions(TransportOptions{HTTPVersion: HTTPVersion2})
		})
		if got := protoCounts(protos); got["HTTP/1.1"] != 0 || got["HTTP/2.0"] == 0 {
			t.Fatalf("protocols = %v, want HTTP/2.0 only", got)
		}
	})
	t.Run("http2 refused by an h1-only server", func(t *testing.T) {
		srv, _, _ := tlsServer(t, false, 0)
		fr, _ := runWithOptions(t, cfg(srv.URL), func(e *Engine) {
			e.SetTLSConfig(trustServer(srv))
			e.SetTransportOptions(TransportOptions{HTTPVersion: HTTPVersion2})
		})
		if fr.Metrics.SuccessfulRequests != 0 || fr.Metrics.FailedRequests == 0 {
			t.Fatalf("an h1-only server must fail forced HTTP/2: %d ok, %d failed", fr.Metrics.SuccessfulRequests, fr.Metrics.FailedRequests)
		}
	})
	t.Run("h2c over http", func(t *testing.T) {
		var h2 atomic.Int64
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ProtoMajor == 2 {
				h2.Add(1)
			}
		}))
		srv.Config.Protocols = new(http.Protocols)
		srv.Config.Protocols.SetHTTP1(true)
		srv.Config.Protocols.SetUnencryptedHTTP2(true)
		srv.Start()
		defer srv.Close()
		fr, _ := runWithOptions(t, cfg(srv.URL), func(e *Engine) {
			e.SetTransportOptions(TransportOptions{HTTPVersion: HTTPVersion2})
		})
		if fr.Metrics.TotalRequests == 0 || h2.Load() != fr.Metrics.TotalRequests {
			t.Fatalf("h2c requests = %d of %d", h2.Load(), fr.Metrics.TotalRequests)
		}
	})
}

// --connect-to: the URL names a host that does not exist; the dial goes
// to the test server, and the Host header keeps the URL's name.
func TestConnectTo(t *testing.T) {
	var host atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { host.Store(r.Host) }))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	cfg := models.TestConfig{URL: "http://brench-test.invalid:8080/", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5}
	for _, direct := range []bool{true, false} {
		func() {
			defer func(v bool) { useH1 = v }(useH1)
			useH1 = direct
			fr, _ := runWithOptions(t, cfg, func(e *Engine) {
				e.SetTransportOptions(TransportOptions{ConnectTo: map[string]string{"brench-test.invalid:8080": addr}})
			})
			if fr.Metrics.SuccessfulRequests == 0 || fr.Metrics.FailedRequests != 0 {
				t.Fatalf("direct=%v: %d ok, %d failed (%v)", direct, fr.Metrics.SuccessfulRequests, fr.Metrics.FailedRequests, fr.Errors)
			}
			if h, _ := host.Load().(string); h != "brench-test.invalid:8080" {
				t.Fatalf("Host = %q, want the URL's host", h)
			}
		}()
	}
}

// Host names are case-insensitive: --resolve api.example.com:... must also
// catch http://API.example.com/ (net/http dials the host as written), or the
// run silently went to the real host instead.
func TestConnectToMatchesHostCaseInsensitively(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	cfg := models.TestConfig{URL: "http://Brench-Test.INVALID:8080/", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5}
	for _, direct := range []bool{true, false} {
		func() {
			defer func(v bool) { useH1 = v }(useH1)
			useH1 = direct
			fr, _ := runWithOptions(t, cfg, func(e *Engine) {
				e.SetTransportOptions(TransportOptions{ConnectTo: map[string]string{"brench-test.invalid:8080": addr}})
			})
			if fr.Metrics.SuccessfulRequests == 0 || fr.Metrics.FailedRequests != 0 {
				t.Fatalf("direct=%v: %d ok, %d failed (%v)", direct, fr.Metrics.SuccessfulRequests, fr.Metrics.FailedRequests, fr.Errors)
			}
		}()
	}
}

// The SSRF guard checks the address --connect-to dials.
func TestConnectToKeepsPrivateGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	limits := models.DefaultLimits()
	cfg := models.TestConfig{URL: "http://example.com/", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 2}
	e := NewEngine("guard", cfg, limits)
	e.SetTransportOptions(TransportOptions{ConnectTo: map[string]string{"example.com:80": strings.TrimPrefix(srv.URL, "http://")}})
	// A literal private address is refused before the run (it used to run
	// and measure only refused dials).
	err := e.Start(context.Background())
	if !errors.Is(err, ErrPrivateAddress) || !strings.Contains(err.Error(), "--resolve/--connect-to") {
		t.Fatalf("start: %v, want a private-address refusal naming --resolve", err)
	}
	// A name that resolves to loopback is still refused at dial time.
	e = NewEngine("guard2", cfg, limits)
	e.SetTransportOptions(TransportOptions{ConnectTo: map[string]string{"example.com:80": "localhost.:" + srv.URL[strings.LastIndex(srv.URL, ":")+1:]}})
	if err := e.Start(context.Background()); err != nil {
		t.Skipf("start: %v (no DNS here)", err)
	}
	waitDone(t, e, 10*time.Second)
	fr := e.FinalResult()
	if fr.Metrics.SuccessfulRequests != 0 {
		t.Fatalf("a loopback --connect-to target was reached without --allow-private")
	}
}

// A proxy on loopback without --allow-private: the guarded dialer refuses
// the proxy itself, so every request "failed: blocked" while the target was
// public. Refused before the run with a message naming the proxy.
func TestPrivateProxyIsRefusedUpFront(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1:8080")
	e := NewEngine("p", models.TestConfig{URL: "http://93.184.216.34/", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 2}, models.DefaultLimits())
	e.SetTransportOptions(TransportOptions{Proxy: u})
	err := e.Start(context.Background())
	if !errors.Is(err, ErrPrivateAddress) || !strings.Contains(err.Error(), "proxy 127.0.0.1:8080") {
		t.Fatalf("start: %v", err)
	}
}

func TestProxy(t *testing.T) {
	var proxied atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer target.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
	}))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	cfg := models.TestConfig{URL: target.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5}
	fr, e := runWithOptions(t, cfg, func(e *Engine) { e.SetTransportOptions(TransportOptions{Proxy: pu}) })
	if e.h1 != nil {
		t.Fatal("a proxied run must not take the direct HTTP/1.1 path")
	}
	if fr.Metrics.SuccessfulRequests == 0 || proxied.Load() != fr.Metrics.TotalRequests {
		t.Fatalf("proxied %d of %d requests", proxied.Load(), fr.Metrics.TotalRequests)
	}
}

func TestDisableKeepAlivesAndMaxConns(t *testing.T) {
	var conns atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5, RequestsPerSecond: 50, Executor: models.ExecutorClosed}
	fr, _ := runWithOptions(t, cfg, func(e *Engine) { e.SetTransportOptions(TransportOptions{DisableKeepAlives: true}) })
	if fr.Metrics.TotalRequests < 10 || conns.Load() < fr.Metrics.TotalRequests {
		t.Fatalf("%d connections for %d requests, want one per request", conns.Load(), fr.Metrics.TotalRequests)
	}

	conns.Store(0)
	cfg = models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 8, TimeoutSeconds: 5}
	fr, _ = runWithOptions(t, cfg, func(e *Engine) { e.SetTransportOptions(TransportOptions{MaxConnsPerHost: 2}) })
	if fr.Metrics.SuccessfulRequests == 0 || conns.Load() > 2 {
		t.Fatalf("%d connections with a cap of 2", conns.Load())
	}
}

func TestValidateTransportOptions(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1:3128")
	for _, o := range []TransportOptions{{HTTPVersion: "http3"}, {Proxy: u, ProxyFromEnv: true}, {MaxConnsPerHost: -1}} {
		if ValidateTransportOptions(o) == nil {
			t.Errorf("%+v should be refused", o)
		}
	}
	if err := ValidateTransportOptions(TransportOptions{HTTPVersion: HTTPVersion2, Proxy: u}); err != nil {
		t.Error(err)
	}
}
