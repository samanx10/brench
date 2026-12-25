package compare

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Interleaved vs rounds over https: every round is a fresh engine, so each
// one makes the protocol probe before its clock starts. The probe is never
// measured: each round reports one connection and one TLS handshake per
// worker, and the server sees exactly one extra connection per round.
func TestVsHTTPSProbeIsOutsideEachRound(t *testing.T) {
	t.Setenv("BRENCH_HTTP_CLIENT", "")
	type tgt struct {
		srv   *httptest.Server
		conns atomic.Int64
	}
	mk := func() *tgt {
		g := &tgt{}
		g.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
		g.srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
			if s == http.StateNew {
				g.conns.Add(1)
			}
		}
		g.srv.StartTLS()
		t.Cleanup(g.srv.Close)
		return g
	}
	a, b := mk(), mk()
	pool := x509.NewCertPool()
	pool.AddCert(a.srv.Certificate())
	pool.AddCert(b.srv.Certificate())
	cfg := models.VsConfig{
		Base:    models.TestConfig{Method: "GET", Workers: 2, TimeoutSeconds: 5},
		TargetA: a.srv.URL, TargetB: b.srv.URL, LabelA: "a", LabelB: "b",
		Rounds: 2, RoundSeconds: 1,
	}
	r, err := New("vs-tls", cfg, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	r.newEng = func(id string, c models.TestConfig, l models.Limits) engine {
		e := loadtest.NewEngine(id, c, l)
		e.SetTLSConfig(&tls.Config{RootCAs: pool})
		return e
	}
	r.OnRunEnd(func(side string, round int, fr models.FinalResult) {
		p := fr.Phases
		if fr.Metrics.FailedRequests != 0 || p == nil || p.NewConns != 2 || p.TLS.Count != 2 {
			t.Errorf("%s round %d: %d failed, phases %+v; want 2 measured connections with a handshake each", side, round, fr.Metrics.FailedRequests, p)
		}
	})
	r.Start(context.Background())
	r.Wait()
	if c := r.Result(); c.Status != models.StatusCompleted {
		t.Fatalf("status %s error %q", c.Status, c.Error)
	}
	for name, g := range map[string]*tgt{"a": a, "b": b} {
		if got := g.conns.Load(); got != 6 { // 2 rounds x (2 workers + 1 probe)
			t.Errorf("server %s accepted %d connections, want 6", name, got)
		}
	}
}
