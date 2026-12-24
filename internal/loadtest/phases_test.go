package loadtest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// TestPhasesOverTLS runs a real keep-alive HTTPS load against a local TLS
// server and checks that dial phases are counted once per new connection.
func TestPhasesOverTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Millisecond)
		w.Write(make([]byte, 64<<10))
	}))
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())

	// Use the name, not the IP, so a DNS lookup happens.
	u := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	e := NewEngine("tls", models.TestConfig{URL: u, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5}, testLimits())
	// httptest certificates name 127.0.0.1 and example.com, not localhost.
	e.tlsConfig = &tls.Config{RootCAs: pool, ServerName: "example.com"}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 5*time.Second)
	fr := e.FinalResult()
	p := fr.Phases
	if p == nil || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("phases %+v errors %v", p, fr.Errors)
	}
	if p.NewConns < 1 || p.NewConns > 8 {
		t.Fatalf("newConns %d for 4 keep-alive workers", p.NewConns)
	}
	if p.Connect.Count != p.NewConns || p.TLS.Count != p.NewConns || p.DNS.Count != p.NewConns {
		t.Fatalf("dial phases must be counted once per new connection: dns %d connect %d tls %d new %d",
			p.DNS.Count, p.Connect.Count, p.TLS.Count, p.NewConns)
	}
	// At most 8 new connections (checked above) for every request: the
	// reuse share is whatever that leaves, so check the arithmetic rather
	// than a floor that depends on how many requests a busy machine sent.
	if want := 100 * (1 - float64(p.NewConns)/float64(fr.Metrics.TotalRequests)); math.Abs(p.ConnReusePct-want) > 0.1 {
		t.Fatalf("connReusePct %.1f, want %.1f (%d new of %d)", p.ConnReusePct, want, p.NewConns, fr.Metrics.TotalRequests)
	}
	if p.TTFB.Count != fr.Metrics.TotalRequests || p.Transfer.Count != fr.Metrics.TotalRequests {
		t.Fatalf("ttfb %d transfer %d requests %d", p.TTFB.Count, p.Transfer.Count, fr.Metrics.TotalRequests)
	}
	if p.TTFB.P50 < 2 || p.TLS.P50 <= 0 {
		t.Fatalf("ttfb p50 %.3f (server sleeps 2 ms), tls p50 %.3f", p.TTFB.P50, p.TLS.P50)
	}
}

func TestPhasesWithoutKeepAlive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		w.Write([]byte("bye"))
	}))
	defer srv.Close()
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, RequestsPerSecond: 50, Workers: 2, TimeoutSeconds: 5})
	p := fr.Phases
	if p == nil || p.ConnReusePct != 0 || p.NewConns != fr.Metrics.TotalRequests {
		t.Fatalf("every request needs a new connection: %+v (requests %d)", p, fr.Metrics.TotalRequests)
	}
	if p.Connect.Count != p.NewConns || p.TLS.Count != 0 || p.DNS.Count != 0 {
		t.Fatalf("plain HTTP to an IP: connect %d tls %d dns %d", p.Connect.Count, p.TLS.Count, p.DNS.Count)
	}
}
