package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// The Advanced "TLS & connection" fields build the API-allowed subset of
// tls/http/connection, the API accepts it, and "Copy CLI" emits the
// matching brench run flags.
func TestWebClientOptions(t *testing.T) {
	got := runWebModule(t, `
const c = await import('./js/config.js');
const r = await import('./js/report.js');
const form = { insecure: true, sni: 'api.example.com', tlsMin: '1.3', httpVersion: '2', connectTimeoutMs: 1500, maxConns: 8, keepAlive: true, proxy: 'http://u:pw@proxy.example:3128' };
const opts = c.clientOptions(form, 'http');
const base = { url: 'https://api.example.com/', method: 'GET', headers: {}, body: '', executor: 'closed', workers: 10, requestsPerSecond: 0, durationSeconds: 10, timeoutSeconds: 10 };
const out = {
  opts,
  ws: c.clientOptions({ ...form, keepAlive: false }, 'websocket'),
  noKeep: c.clientOptions({ keepAlive: false }, 'http'),
  none: c.clientOptions({ keepAlive: true }, 'http'),
  cli: c.cliCommand({ ...base, ...opts }, { fromForm: false }),
  hist: c.clientCli({ http: { version: '1.1' }, connection: { resolve: ['api.example.com:443:203.0.113.7'], disableKeepAlive: true } }).join(' '),
  pem: c.cliCommand({ ...base, tls: { caPem: '-----BEGIN CERTIFICATE-----' } }, { fromForm: false }),
  sum: c.clientSummary(opts).join(' · '),
  csv: r.csvHref('a b', 'steps'),
  lpx: c.cliCommand({ ...base, connection: { proxy: '127.0.0.1:8080' } }, { fromForm: false }),
  hidden: c.redactedParts({ url: 'https://api.example.com/', connection: { proxy: 'http://redacted@proxy.example:3128' } }).map((p) => p.name),
  clean: c.withoutRedacted({ url: 'https://api.example.com/', connection: { proxy: 'http://redacted@proxy.example:3128', maxConns: 2 } }).connection,
};
process.stdout.write(JSON.stringify(out));`)
	var r struct {
		Opts, WS, NoKeep, None   json.RawMessage
		CLI, Hist, Pem, Sum, CSV string
		Lpx                      string
		Hidden                   []string
		Clean                    models.ConnectionOptions
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	var cfg models.TestConfig
	dec := json.NewDecoder(strings.NewReader(`{"url":"https://api.example.com/",` + strings.TrimPrefix(string(r.Opts), "{")))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("form options are not TestConfig fields: %v %s", err, r.Opts)
	}
	if cfg.TLS == nil || !cfg.TLS.Insecure || cfg.TLS.SNI != "api.example.com" || cfg.TLS.MinVersion != "1.3" || cfg.HTTP == nil || cfg.HTTP.Version != "2" ||
		cfg.Connection == nil || cfg.Connection.ConnectTimeoutMs != 1500 || cfg.Connection.MaxConns != 8 || cfg.Connection.DisableKeepAlive || cfg.Connection.Proxy != "http://u:pw@proxy.example:3128" {
		t.Fatalf("options = %s", r.Opts)
	}
	if err := loadtest.CheckRemoteConfig(cfg); err != nil {
		t.Fatalf("the API refuses the form's options: %v", err)
	}
	if string(r.WS) != `{"tls":{"insecure":true,"sni":"api.example.com","minVersion":"1.3"},"connection":{"connectTimeoutMs":1500}}` {
		t.Errorf("websocket keeps HTTP-only options: %s", r.WS)
	}
	if string(r.NoKeep) != `{"connection":{"disableKeepAlive":true}}` || string(r.None) != `{}` {
		t.Errorf("keep-alive: %s, none: %s", r.NoKeep, r.None)
	}
	for _, f := range []string{" -k ", "--sni api.example.com", "--tls-min 1.3", "--http2", "--connect-timeout 1500ms", "--max-conns 8", "--proxy http://u:pw@proxy.example:3128"} {
		if !strings.Contains(r.CLI, f) {
			t.Errorf("copy CLI %q lacks %q", r.CLI, f)
		}
	}
	if r.Hist != "--http1 --resolve api.example.com:443:203.0.113.7 --disable-keepalive" {
		t.Errorf("history flags: %s", r.Hist)
	}
	if !strings.Contains(r.Pem, "-f brench.json") || !strings.Contains(r.Pem, "inline CA") {
		t.Errorf("an inline CA needs the config file: %s", r.Pem)
	}
	if r.Sum != "skip cert checks · TLS 1.3+ · SNI api.example.com · HTTP/2 · 8 conns max · connect 1500 ms · via proxy.example:3128" {
		t.Errorf("summary: %s", r.Sum)
	}
	if !strings.Contains(r.Lpx, "--proxy 127.0.0.1:8080") || !strings.Contains(r.Lpx, "--allow-loopback") {
		t.Errorf("a loopback proxy needs --allow-loopback: %s", r.Lpx)
	}
	if strings.Join(r.Hidden, ",") != "proxy login" || r.Clean.Proxy != "http://proxy.example:3128" || r.Clean.MaxConns != 2 {
		t.Errorf("stored proxy login: hidden %v, rerun connection %+v", r.Hidden, r.Clean)
	}
	if r.CSV != "/api/tests/a%20b/csv?kind=steps" {
		t.Errorf("csv href: %s", r.CSV)
	}
}
