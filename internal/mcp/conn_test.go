package mcp

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func toolText(r callResult) string {
	s := ""
	for _, ct := range r.Content {
		s += ct.Text
	}
	return s
}

// run_benchmark takes the safe client options: an inline CA and a forced
// HTTP version reach the engine.
func TestRunBenchmarkClientOptions(t *testing.T) {
	var h2 atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 {
			h2.Add(1)
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim, ReportDir: t.TempDir()})
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	r := c.tool("run_benchmark", map[string]any{"url": srv.URL, "durationSeconds": 1, "workers": 1, "allowPrivate": true, "save": false,
		"tls": map[string]any{"caPem": ca, "minVersion": "1.2"}, "http": map[string]any{"version": "1.1"},
		"connection": map[string]any{"connectTimeoutMs": 2000, "maxConns": 1}})
	if r.IsError || !strings.Contains(string(r.Structured), `"failed":0`) || strings.Contains(string(r.Structured), `"requests":0,`) {
		t.Fatalf("run: %s %s", toolText(r), r.Structured)
	}
	if h2.Load() != 0 {
		t.Fatalf("http.version 1.1 sent %d HTTP/2 requests", h2.Load())
	}

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"tls": map[string]any{"caFile": "/etc/ssl/ca.pem"}}, "caFile is local-only"},
		{map[string]any{"tls": map[string]any{"certFile": "c.pem"}}, "certFile is local-only"},
		{map[string]any{"connection": map[string]any{"proxy": "env"}}, `connection.proxy "env"`},
		{map[string]any{"connection": map[string]any{"proxy": "http://127.0.0.1:3128"}}, "proxy 127.0.0.1:3128"},
		{map[string]any{"connection": map[string]any{"resolve": []string{"203.0.113.7:443:127.0.0.1"}}}, "private"},
		{map[string]any{"tls": map[string]any{"caPem": strings.Repeat("a", 70<<10)}}, "tls.caPem"},
	} {
		args := map[string]any{"url": "https://203.0.113.7/", "durationSeconds": 1, "workers": 1, "save": false}
		for k, v := range tc.args {
			args[k] = v
		}
		if r := c.tool("run_benchmark", args); !r.IsError || !strings.Contains(toolText(r), tc.want) {
			t.Errorf("%v: %s, want an error with %q", tc.args, toolText(r), tc.want)
		}
	}
}

// A proxy URL is taken over MCP: the run goes through it. (Loopback here,
// so allowPrivate; without it the engine's proxy guard applies, tested in
// loadtest.)
func TestRunBenchmarkThroughProxy(t *testing.T) {
	var proxied atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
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
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim, ReportDir: t.TempDir()})
	r := c.tool("run_benchmark", map[string]any{"url": target.URL, "durationSeconds": 1, "workers": 1, "allowPrivate": true, "save": false,
		"connection": map[string]any{"proxy": proxy.URL}})
	if r.IsError || proxied.Load() == 0 || !strings.Contains(string(r.Structured), `"failed":0`) {
		t.Fatalf("run through the proxy: %s, %d proxied", toolText(r), proxied.Load())
	}
}
