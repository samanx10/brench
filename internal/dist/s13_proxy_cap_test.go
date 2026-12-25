package dist

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// A proxy URL reaches the agents (proxy1): every request goes to the proxy,
// none straight to the target. An agent without proxy1 is refused first.
func TestDistProxyNeedsProxyCap(t *testing.T) {
	srv, hits := target(t)
	var proxied atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != strings.TrimPrefix(srv.URL, "http://") {
			http.Error(w, "unexpected host "+r.URL.Host, http.StatusBadGateway)
			return
		}
		proxied.Add(1)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(proxy.Close)

	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 1
	cfg.Workers = 2
	cfg.Connection = &models.ConnectionOptions{Proxy: proxy.URL}
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	res, err := Run(context.Background(), "px", cfg, []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Final.Metrics.TotalRequests == 0 || res.Final.Metrics.FailedRequests != 0 || proxied.Load() == 0 || hits.Load() != 0 {
		t.Fatalf("total %d failed %d proxied %d direct %d", res.Final.Metrics.TotalRequests, res.Final.Metrics.FailedRequests, proxied.Load(), hits.Load())
	}

	old := capsAgent(t, CapProto, CapStages, CapConn, CapSeedCount, CapData, CapStageCap)
	res, err = Run(context.Background(), "px-old", cfg, []Endpoint{old}, Options{})
	if err == nil || res == nil || !strings.Contains(res.Agents[0].Error, "does not send through a proxy") {
		t.Fatalf("old agent: %v %+v", err, res)
	}
}
