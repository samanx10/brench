package dist

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// A config's tls and http options travel to agents and apply there: the
// agents trust the inline CA (no testAgentTLS) and keep an h2 server on
// HTTP/1.1.
func TestDistAgentsApplyConfigClientOptions(t *testing.T) {
	var h11, other atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 1 {
			h11.Add(1)
		} else {
			other.Add(1)
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)

	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 1
	cfg.TLS = &models.TLSOptions{CAPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))}
	cfg.HTTP = &models.HTTPOptions{Version: "1.1"}
	cfg.Connection = &models.ConnectionOptions{ConnectTimeoutMs: 2000}
	res, err := Run(context.Background(), "conn", cfg, twoAgents(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	if fr.Metrics.TotalRequests == 0 || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("%d requests, %d failed %v", fr.Metrics.TotalRequests, fr.Metrics.FailedRequests, fr.Errors)
	}
	if other.Load() != 0 || h11.Load() == 0 {
		t.Fatalf("server saw %d HTTP/1.1 and %d HTTP/2 requests", h11.Load(), other.Load())
	}
}

// An agent applies the remote rules to what it receives: no file paths, no
// proxy, and resolve destinations under its own private-address rule.
func TestAgentRefusesUnsafeClientOptions(t *testing.T) {
	cases := map[string]func(*models.TestConfig){
		"tls.caFile":       func(c *models.TestConfig) { c.TLS = &models.TLSOptions{CAFile: "/etc/ssl/ca.pem"} },
		"tls.certFile":     func(c *models.TestConfig) { c.TLS = &models.TLSOptions{CertFile: "c.pem", KeyFile: "k.pem"} },
		"connection.proxy": func(c *models.TestConfig) { c.Connection = &models.ConnectionOptions{Proxy: "env"} },
		"connection.resolve": func(c *models.TestConfig) {
			c.Connection = &models.ConnectionOptions{Resolve: []string{"203.0.113.7:443:127.0.0.1"}}
		},
	}
	for want, mut := range cases {
		cfg := baseConfig("https://203.0.113.7/")
		cfg.DurationSeconds = 1
		mut(&cfg)
		opts := AgentOptions{Limits: testLimits(false), Progress: 200 * time.Millisecond}
		res, err := Run(context.Background(), "unsafe", cfg, []Endpoint{pipeAgent(t, "a", opts)}, Options{})
		if err == nil || res == nil || len(res.Agents) != 1 || !strings.Contains(res.Agents[0].Error, want) {
			var msg string
			if res != nil && len(res.Agents) == 1 {
				msg = res.Agents[0].Error
			}
			t.Errorf("%s: err %v, agent %q", want, err, msg)
		}
	}
}

// An agent from before CapConn would drop the options and measure another
// client: the controller refuses it.
func TestDistClientOptionsRefuseAgentWithoutCapability(t *testing.T) {
	cfg := baseConfig("http://127.0.0.1:1/")
	cfg.TLS = &models.TLSOptions{Insecure: true}
	res, err := Run(context.Background(), "t-old", cfg, []Endpoint{oldAgent(t)}, Options{})
	if err == nil || res == nil || len(res.Agents) != 1 || !strings.Contains(res.Agents[0].Error, "does not apply the config's tls, http and connection options") {
		t.Fatalf("old agent: %v %+v", err, res)
	}
}
