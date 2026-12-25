package dist

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Agents run the engine, so each one makes the https protocol probe before
// its clock starts: the run is HTTP/1.1 on the direct path, the merged
// report counts only the measured connections (one per worker, one TLS
// handshake each), and the probes are the only extra connections the
// server sees.
func TestDistHTTPSAgentsProbeOutsideTheWindow(t *testing.T) {
	t.Setenv("BRENCH_HTTP_CLIENT", "")
	var conns, h11, other atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Proto == "HTTP/1.1" {
			h11.Add(1)
		} else {
			other.Add(1)
		}
		w.Write([]byte("ok"))
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.StartTLS() // HTTP/1.1 only: httptest does not enable h2 by default
	t.Cleanup(srv.Close)

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	testAgentTLS = &tls.Config{RootCAs: pool}
	t.Cleanup(func() { testAgentTLS = nil })

	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := baseConfig(srv.URL)
	res, err := Run(context.Background(), "h1tls", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	if res.Partial || fr.Test.Status != models.StatusCompleted || fr.Metrics.FailedRequests != 0 || fr.Metrics.TotalRequests == 0 {
		t.Fatalf("status %q partial %v: %d requests, %d failed %v", fr.Test.Status, res.Partial, fr.Metrics.TotalRequests, fr.Metrics.FailedRequests, fr.Errors)
	}
	if other.Load() != 0 || h11.Load() < fr.Metrics.TotalRequests {
		t.Fatalf("server saw %d HTTP/1.1 and %d other requests for %d measured", h11.Load(), other.Load(), fr.Metrics.TotalRequests)
	}
	if p := fr.Phases; p == nil || p.NewConns != 4 || p.TLS.Count != 4 {
		t.Fatalf("phases %+v: want 4 measured connections with a TLS handshake each", fr.Phases)
	}
	if got := conns.Load(); got != 6 { // 4 workers + one probe per agent
		t.Fatalf("server accepted %d connections, want 6 (4 workers + 2 probes)", got)
	}
	if fr.DurationSec < 1.9 || fr.DurationSec > 2.5 {
		t.Fatalf("duration %v, want about 2 s", fr.DurationSec)
	}
}
