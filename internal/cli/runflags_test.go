package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func runJSON(t *testing.T, args ...string) (models.FinalResult, int, string) {
	t.Helper()
	a, out, errb, _ := testApp(t)
	code := a.Main(append(args, "--allow-private", "--no-live", "-o", "json"))
	var fr models.FinalResult
	if code != ExitUsage && out.Len() > 0 {
		if err := json.Unmarshal(out.Bytes(), &fr); err != nil {
			t.Fatalf("decode -o json: %v\n%s", err, out)
		}
	}
	return fr, code, errb.String()
}

func usage(t *testing.T, want string, args ...string) {
	t.Helper()
	a, _, errb, _ := testApp(t)
	if code := a.Main(args); code != ExitUsage {
		t.Fatalf("%v: exit %d, want 2\n%s", args, code, errb)
	}
	if !strings.Contains(errb.String(), want) {
		t.Fatalf("%v: stderr does not mention %q:\n%s", args, want, errb)
	}
}

func TestRequestsFlag(t *testing.T) {
	srv := target(t)
	fr, code, errs := runJSON(t, srv.URL, "-n", "40", "-c", "2")
	if code != ExitOK || fr.Metrics.TotalRequests != 40 || fr.Test.Status != models.StatusCompleted {
		t.Fatalf("exit %d, %d requests, status %s: %s", code, fr.Metrics.TotalRequests, fr.Test.Status, errs)
	}
	// With --rate, the count sets the duration.
	fr, code, errs = runJSON(t, srv.URL, "-n", "20", "--rate", "20")
	if code != ExitOK || fr.Test.Config.DurationSeconds != 1 || !strings.Contains(errs, "sends 20 requests in 1s") {
		t.Fatalf("exit %d, duration %d: %s", code, fr.Test.Config.DurationSeconds, errs)
	}
	// Any count: 25 at 20/s is 1.25 s, a partial last second.
	fr, code, errs = runJSON(t, srv.URL, "-n", "25", "--rate", "20")
	if code != ExitOK || fr.Metrics.TotalRequests+fr.Metrics.DroppedIterations != 25 || fr.DurationSec != 1.25 || len(fr.Intervals) != 2 ||
		fr.Intervals[1].Requests+fr.Intervals[1].Dropped != 5 || !strings.Contains(errs, "in 1.25s") {
		t.Fatalf("exit %d, %d requests, %vs, windows %+v: %s", code, fr.Metrics.TotalRequests, fr.DurationSec, fr.Intervals, errs)
	}
	usage(t, "needs 1.25s, but -d is 1s", srv.URL, "--allow-private", "-n", "25", "--rate", "20", "-d", "1s")
	usage(t, "at least 1", srv.URL, "--allow-private", "-n", "0")
	usage(t, "--requests", "vs", srv.URL, srv.URL, "--allow-private", "-n", "10")
}

func TestMaxRateFlag(t *testing.T) {
	srv := target(t)
	fr, code, _ := runJSON(t, srv.URL, "--max-rate", "30", "-d", "1")
	if code != ExitOK || fr.Test.Config.Executor != models.ExecutorClosed || fr.Metrics.TotalRequests > 35 {
		t.Fatalf("exit %d, executor %s, %d requests", code, fr.Test.Config.Executor, fr.Metrics.TotalRequests)
	}
	usage(t, "pick one", srv.URL, "--allow-private", "--max-rate", "10", "--rate", "10")
	usage(t, "at least 1", srv.URL, "--allow-private", "--max-rate", "0")
}

func TestSLOFlag(t *testing.T) {
	srv := target(t)
	fr, code, _ := runJSON(t, srv.URL, "-n", "20", "--slo", "p99<10s", "--slo", "error-rate<1%")
	if code != ExitOK || fr.SLO == nil || !fr.SLO.Pass || len(fr.SLO.Checks) != 2 {
		t.Fatalf("exit %d, slo %+v", code, fr.SLO)
	}
	fr, code, _ = runJSON(t, srv.URL, "-n", "20", "--slo", "p50<0.000001ms")
	if code != ExitAssertions || fr.SLO == nil || fr.SLO.Pass || fr.SLO.Checks[0].Measured != true {
		t.Fatalf("exit %d, slo %+v, want a miss and exit 1", code, fr.SLO)
	}
	// Terminal summary lists the checks.
	a, out, _, _ := testApp(t)
	a.Main([]string{srv.URL, "--allow-private", "--no-live", "-n", "10", "--slo", "p99<10s"})
	if !strings.Contains(out.String(), "SLO") || !strings.Contains(out.String(), "p99") {
		t.Fatalf("report has no SLO section:\n%s", out)
	}
	usage(t, "unknown metric", srv.URL, "--allow-private", "--slo", "latency99<5")
	// slo: in a config file.
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "c.yaml")
	os.WriteFile(cfgPath, []byte("url: "+srv.URL+"\nslo: \"requests>=1000000\"\n"), 0o644)
	fr, code, _ = runJSON(t, "run", "-f", cfgPath, "-n", "5")
	if code != ExitAssertions || fr.SLO == nil || fr.SLO.Spec != "requests>=1000000" {
		t.Fatalf("config slo: exit %d, %+v", code, fr.SLO)
	}
}

func TestRequestHelperFlags(t *testing.T) {
	var auth, ctype, custom, body atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		ctype.Store(r.Header.Get("Content-Type"))
		custom.Store(r.Header.Get("X-From-File"))
		b := make([]byte, 64)
		n, _ := r.Body.Read(b)
		body.Store(string(b[:n]))
	}))
	defer srv.Close()
	dir := t.TempDir()
	hf := filepath.Join(dir, "h.txt")
	os.WriteFile(hf, []byte("# comment\nX-From-File: yes\n\n"), 0o644)
	bf := filepath.Join(dir, "b.json")
	os.WriteFile(bf, []byte(`{"a":1}`), 0o644)

	_, code, errs := runJSON(t, srv.URL, "-n", "2", "-u", "alice:secret", "--header-file", hf, "--content-type", "application/json", "-m", "POST", "-b", "@"+bf)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if auth.Load() != "Basic YWxpY2U6c2VjcmV0" || ctype.Load() != "application/json" || custom.Load() != "yes" || body.Load() != `{"a":1}` {
		t.Fatalf("auth %q ctype %q header %q body %q", auth.Load(), ctype.Load(), custom.Load(), body.Load())
	}
	fr, _, _ := runJSON(t, srv.URL, "-n", "1", "--bearer", "tok123")
	if auth.Load() != "Bearer tok123" {
		t.Fatalf("bearer sent %q", auth.Load())
	}
	if b, _ := json.Marshal(fr); strings.Contains(string(b), "tok123") {
		t.Fatal("the bearer token leaked into the JSON report")
	}
	usage(t, "not both", srv.URL, "--allow-private", "-u", "a:b", "--bearer", "x")
	usage(t, "user:password", srv.URL, "--allow-private", "-u", "alice")
	usage(t, "keep one", srv.URL, "--allow-private", "--bearer", "x", "-H", "Authorization: y")
	usage(t, "line 1", srv.URL, "--allow-private", "--header-file", writeFile(t, "bad.txt", "not a header"))
	usage(t, "read -b @", srv.URL, "--allow-private", "-b", "@"+filepath.Join(dir, "missing"))
}

func writeCertPEM(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ca.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTLSFlags(t *testing.T) {
	var protos sync2
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { protos.add(r.Proto) }))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	ca := writeCertPEM(t, srv)

	fr, code, errs := runJSON(t, srv.URL, "-n", "5")
	if fr.Metrics.SuccessfulRequests != 0 || !strings.Contains(errs, "--cacert") {
		t.Fatalf("an untrusted cert must fail with a --cacert hint: exit %d, %d ok\n%s", code, fr.Metrics.SuccessfulRequests, errs)
	}
	fr, _, _ = runJSON(t, srv.URL, "-n", "5", "--cacert", ca)
	if fr.Metrics.SuccessfulRequests != 5 {
		t.Fatalf("--cacert: %d ok, errors %v", fr.Metrics.SuccessfulRequests, fr.Errors)
	}
	protos.reset()
	fr, _, _ = runJSON(t, srv.URL, "-n", "5", "-k", "--http1")
	if fr.Metrics.SuccessfulRequests != 5 || protos.has("HTTP/2.0") {
		t.Fatalf("-k --http1: %d ok, protocols %v", fr.Metrics.SuccessfulRequests, protos.list())
	}
	protos.reset()
	fr, _, _ = runJSON(t, srv.URL, "-n", "5", "--cacert", ca, "--http2", "--tls-min", "1.3")
	if fr.Metrics.SuccessfulRequests != 5 || protos.has("HTTP/1.1") {
		t.Fatalf("--http2: %d ok, protocols %v", fr.Metrics.SuccessfulRequests, protos.list())
	}
	usage(t, "pick one", srv.URL, "--allow-private", "--http1", "--http2")
	usage(t, "no PEM certificate", srv.URL, "--allow-private", "--cacert", writeFile(t, "x.pem", "nope"))
	usage(t, "--tls-min", srv.URL, "--allow-private", "-k", "--tls-min", "2")
	usage(t, "--key needs --cert", srv.URL, "--allow-private", "--key", ca)
	usage(t, "has no effect", srv.URL, "--allow-private", "-k", "--cacert", ca)
}

// mutual TLS: the server requires a client certificate.
func TestClientCertFlags(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	srv.StartTLS()
	defer srv.Close()
	ca := writeCertPEM(t, srv)
	cert, key := clientCert(t)
	fr, _, _ := runJSON(t, srv.URL, "-n", "3", "--cacert", ca)
	if fr.Metrics.SuccessfulRequests != 0 {
		t.Fatal("the server requires a client certificate; requests without one must fail")
	}
	fr, _, errs := runJSON(t, srv.URL, "-n", "3", "--cacert", ca, "--cert", cert, "--key", key)
	if fr.Metrics.SuccessfulRequests != 3 {
		t.Fatalf("--cert/--key: %d ok, %v %s", fr.Metrics.SuccessfulRequests, fr.Errors, errs)
	}
}

func TestConnectionFlags(t *testing.T) {
	var host atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { host.Store(r.Host) }))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	fr, _, errs := runJSON(t, "http://brench.invalid:"+port+"/", "-n", "3", "--resolve", "brench.invalid:"+port+":127.0.0.1")
	if fr.Metrics.SuccessfulRequests != 3 || host.Load() != "brench.invalid:"+port {
		t.Fatalf("--resolve: %d ok, Host %v, %s", fr.Metrics.SuccessfulRequests, host.Load(), errs)
	}
	fr, _, _ = runJSON(t, "http://brench.invalid:9/", "-n", "3", "--connect-to", "brench.invalid:9:127.0.0.1:"+port, "--connect-timeout", "2s", "--disable-keepalive")
	if fr.Metrics.SuccessfulRequests != 3 {
		t.Fatalf("--connect-to: %d ok", fr.Metrics.SuccessfulRequests)
	}
	fr, _, _ = runJSON(t, srv.URL, "-n", "6", "-c", "3", "--max-conns", "1", "--seed", "7")
	if fr.Metrics.SuccessfulRequests != 6 {
		t.Fatalf("--max-conns: %d ok", fr.Metrics.SuccessfulRequests)
	}
	usage(t, "host:port:address", srv.URL, "--allow-private", "--resolve", "nope")
	usage(t, "not an IP address", srv.URL, "--allow-private", "--resolve", "a.example:443:b.example")
	usage(t, "host:port:host2:port2", srv.URL, "--allow-private", "--connect-to", "a:1:b")
	usage(t, "more than 0", srv.URL, "--allow-private", "--connect-timeout", "0")
	usage(t, "is not a URL", srv.URL, "--allow-private", "--proxy", "http://")
	usage(t, "whole number", srv.URL, "--allow-private", "--seed", "-1")
	usage(t, "drop one", srv.URL, "--allow-private", "--disable-keepalive", "--max-conns", "2")
	usage(t, "HTTP runs only", "ws", "ws://127.0.0.1:1/", "--allow-private", "--message", "x", "--http2")
	// --agents: TLS and connection flags travel in the config, under the
	// remote rules (no environment proxy, no client key; a proxy URL goes
	// to the agents, which apply the proxy guard).
	usage(t, `connection.proxy "env"`, srv.URL, "--allow-private", "--agents", "127.0.0.1:1", "--proxy", "env")
	usage(t, "tls.certFile names a file", srv.URL, "--allow-private", "--agents", "127.0.0.1:1", "--cert", "c.pem", "--key", "k.pem")
	usage(t, "cannot be split across 2 agents", srv.URL, "--allow-private", "--agents", "127.0.0.1:1,127.0.0.1:2", "-n", "1")
}

func TestProxyFlag(t *testing.T) {
	var proxied atomic.Int64
	tgt := target(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		resp.Body.Close()
	}))
	defer proxy.Close()
	fr, _, _ := runJSON(t, tgt.URL, "-n", "4", "-x", proxy.URL)
	if fr.Metrics.SuccessfulRequests != 4 || proxied.Load() != 4 {
		t.Fatalf("--proxy: %d ok, %d proxied", fr.Metrics.SuccessfulRequests, proxied.Load())
	}
}

func TestOutputFlag(t *testing.T) {
	srv := target(t)
	dir := t.TempDir()
	for _, f := range []string{"r.json", "r.md", "r.xml", "r.html", "r.csv"} {
		a, _, errb, _ := testApp(t)
		if code := a.Main([]string{srv.URL, "--allow-private", "--no-live", "-n", "5", "-o", filepath.Join(dir, f)}); code != ExitOK {
			t.Fatalf("-o %s: exit %d %s", f, code, errb)
		}
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.Size() == 0 {
			t.Fatalf("-o %s wrote nothing", f)
		}
	}
	csv, _ := os.ReadFile(filepath.Join(dir, "r.csv"))
	if !strings.HasPrefix(string(csv), "t_s,requests,throughput_per_s,ok,failed,p50_ms") {
		t.Fatalf("csv header: %q", csv)
	}
	a, out, errb, _ := testApp(t)
	a.Main([]string{srv.URL, "--allow-private", "--no-live", "-n", "5", "-o", "md"})
	if !strings.Contains(out.String(), "|") || !strings.Contains(errb.String(), "Latency") && errb.Len() == 0 {
		t.Fatalf("-o md: stdout %q", out)
	}
	a, out, _, _ = testApp(t)
	a.Main([]string{srv.URL, "--allow-private", "--no-live", "-n", "5", "-o", "quiet"})
	if !strings.HasPrefix(out.String(), "brench: ") || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("-o quiet: %q", out)
	}
	usage(t, "give a format", srv.URL, "--allow-private", "-o", "yaml")
	usage(t, "only one output", srv.URL, "--allow-private", "-o", "json", "--md", "-")
	a, _, _, _ = testApp(t)
	if code := a.Main([]string{srv.URL, "--allow-private", "--no-live", "-n", "5", "--html", filepath.Join(dir, "x.html"), "--csv", filepath.Join(dir, "x.csv")}); code != ExitOK {
		t.Fatalf("--html/--csv exit %d", code)
	}
}

// Every long flag 'brench help run' documents is one parseRunArgs accepts,
// and every flag it accepts is documented (hidden aliases excepted).
func TestRunHelpMatchesFlags(t *testing.T) {
	hidden := map[string]bool{"workers": true, "rps": true, "url": true, "ramp-up": true, "markdown": true, "ca-cert": true, "http1.1": true, "user": true, "no-keepalive": true}
	documented := map[string]bool{}
	for _, f := range helpFlags(runHelp) {
		documented[strings.TrimLeft(f, "-")] = true
	}
	for name := range documented {
		if name == "help" || loopBoolFlags[name] || loopValueFlags[name] {
			continue // taken before the run flags (takeLoopFlags)
		}
		args := []string{"--" + name}
		if len(name) == 1 {
			args = []string{"-" + name}
		}
		_, err := parseRunArgs(append(args, "1"))
		if err != nil && strings.Contains(err.Error(), "not defined") || err != nil && strings.Contains(err.Error(), "unknown flag") {
			t.Errorf("help documents %s but run does not accept it: %v", args[0], err)
		}
	}
	for _, n := range runFlagNames() {
		if !documented[n] && !hidden[n] {
			t.Errorf("run accepts --%s but 'brench help run' does not document it", n)
		}
	}
}

func TestCompletionScripts(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish", "powershell"} {
		a, out, errb, _ := testApp(t)
		if code := a.Main([]string{"completion", sh}); code != ExitOK {
			t.Fatalf("%s: exit %d %s", sh, code, errb)
		}
		for _, want := range []string{"slo", "cacert", "share-server", "completion"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s completion lacks %s", sh, want)
			}
		}
		if sh == "bash" && !strings.Contains(out.String(), "csv csv:steps") {
			t.Error("bash completion of -o lacks csv:steps")
		}
	}
	usage(t, "unknown shell", "completion", "tcsh")
	usage(t, "name one shell", "completion")
}

func TestDidYouMeanNewFlags(t *testing.T) {
	usage(t, "--cacert", "https://example.com", "--cacrt", "x")
	usage(t, "--slo", "https://example.com", "--sloo", "p99<1")
}

// helpers

type sync2 struct {
	mu sync.Mutex
	m  map[string]bool
}

func (s *sync2) add(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]bool{}
	}
	s.m[p] = true
}
func (s *sync2) has(p string) bool { s.mu.Lock(); defer s.mu.Unlock(); return s.m[p] }
func (s *sync2) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k := range s.m {
		out = append(out, k)
	}
	return out
}
func (s *sync2) reset() { s.mu.Lock(); s.m = nil; s.mu.Unlock() }

// clientCert writes a self-signed client certificate and its key as PEM.
func clientCert(t *testing.T) (certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "brench-test-client"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath = writeFile(t, "client.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
	keyPath = writeFile(t, "client-key.pem", string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})))
	return certPath, keyPath
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStagesFlag(t *testing.T) {
	srv := target(t)
	fr, code, errs := runJSON(t, srv.URL, "--stages", "1s:40,1s:40")
	if code != ExitOK || fr.Test.Config.DurationSeconds != 2 || fr.Test.Config.RequestsPerSecond != 40 || len(fr.Test.Config.Stages) != 2 {
		t.Fatalf("exit %d, config %+v: %s", code, fr.Test.Config, errs)
	}
	if sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; sent != 60 {
		t.Fatalf("sent + dropped = %d, want 60 (20 ramping, 40 holding)", sent)
	}
	usage(t, "DURATION:RATE", srv.URL, "--allow-private", "--stages", "30s")
	usage(t, "whole number", srv.URL, "--allow-private", "--stages", "30s:fast")
	usage(t, "drop --rate", srv.URL, "--allow-private", "--stages", "1s:10", "--rate", "10")
	usage(t, "drop -d", srv.URL, "--allow-private", "--stages", "1s:10", "-d", "5s")
	usage(t, "--stages", "vs", srv.URL, srv.URL, "--allow-private", "--stages", "1s:10")
	if p, err := parseStages("30s:100, 1m:500/s,90:0"); err != nil || len(p) != 3 || p[1].DurationSeconds != 60 || p[1].Rate != 500 || p[2].DurationSeconds != 90 {
		t.Fatalf("parseStages: %+v %v", p, err)
	}
}

func TestWorkerStagesFlag(t *testing.T) {
	srv := target(t)
	fr, code, errs := runJSON(t, srv.URL, "--stages", "1s:4w,1s:4w,1s:0w")
	cfg := fr.Test.Config
	if code != ExitOK || cfg.Executor != models.ExecutorClosed || cfg.Workers != 4 || cfg.DurationSeconds != 3 || cfg.RequestsPerSecond != 0 || len(cfg.Stages) != 3 {
		t.Fatalf("exit %d, config %+v: %s", code, cfg, errs)
	}
	var got []float64
	for _, iv := range fr.Intervals {
		got = append(got, iv.Workers)
	}
	if len(got) != 3 || got[0] != 2.5 || got[1] != 4 || got[2] != 2.5 {
		t.Fatalf("workers per window %v", got)
	}
	if p, err := parseStages("30s:10W, 1m:50w,30s:0w"); err != nil || p[0].Workers != 10 || p[1].Workers != 50 || p[2].Workers != 0 || p[0].Rate != 0 {
		t.Fatalf("parseStages: %+v %v", p, err)
	}
	if s := stagesText([]models.Stage{{DurationSeconds: 30, Workers: 10}, {DurationSeconds: 60}}); s != "30s:10w,1m:0w" {
		t.Fatalf("stagesText %q", s)
	}
	usage(t, "mixes rates and workers", srv.URL, "--allow-private", "--stages", "1s:10,1s:4w")
	usage(t, "drop -c", srv.URL, "--allow-private", "--stages", "1s:4w", "-c", "8")
	usage(t, "drop --executor", srv.URL, "--allow-private", "--stages", "1s:4w", "--executor", "constant-rate")
	usage(t, "whole number", srv.URL, "--allow-private", "--stages", "1s:-2w")
	usage(t, "0 workers", srv.URL, "--allow-private", "--stages", "1s:0w")
}

func TestSeedInSummary(t *testing.T) {
	srv := target(t)
	fr, code, errs := runJSON(t, srv.URL, "-n", "10", "--seed", "99")
	if code != ExitOK || fr.Environment == nil || fr.Environment.Seed == nil || *fr.Environment.Seed != 99 {
		t.Fatalf("exit %d, env %+v: %s", code, fr.Environment, errs)
	}
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{srv.URL, "--allow-private", "--no-live", "-n", "10", "--seed", "99"}); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out.String(), "seed 99 (--seed 99 repeats the random picks)") {
		t.Fatalf("summary has no seed:\n%s", out)
	}
}

func TestContradictoryFlags(t *testing.T) {
	srv := target(t)
	usage(t, "pick one", srv.URL, "--allow-private", "--live", "--no-live")
	usage(t, "pick one", srv.URL, "--allow-private", "-q", "--live")
	usage(t, "at least 1s", srv.URL, "--allow-private", "--timeout", "0")
}

// -o csv and --csv write the per-second windows, -o csv:steps and
// -o FILE.steps.csv the per-step table, both through render's CSV writers.
func TestCSVOutputsUseTheRenderWriters(t *testing.T) {
	for in, want := range map[string]string{"csv": "csv", "csv:steps": "csv:steps", "r.csv": "csv", "R.Steps.CSV": "csv:steps"} {
		o := runOptions{output: in, set: map[string]bool{"output": true}}
		got, err := o.outputTargets()
		if err != nil || len(got) != 1 || got[0].format != want {
			t.Errorf("-o %s: %+v %v, want %s", in, got, err, want)
		}
	}
	fr := models.FinalResult{
		Intervals: []models.IntervalStat{{T: 1, Requests: 10, RPS: 10, OK: 10, P50Ms: 1, P95Ms: 2, P99Ms: 3, MaxMs: 4}},
		Steps:     []models.StepStats{{Name: "=login", Requests: 5, Latency: models.LatencyStats{P50: 1}}},
	}
	var w, empty strings.Builder
	if err := WriteCSV(&w, fr); err != nil || !strings.HasPrefix(w.String(), "t_s,requests,throughput_per_s") || !strings.Contains(w.String(), "\n1,10,10,10,0,1,2,3,4,0,0") {
		t.Errorf("windows csv %q %v", w.String(), err)
	}
	if err := WriteCSV(&empty, models.FinalResult{}); err != nil || strings.Count(empty.String(), "\n") != 1 {
		t.Errorf("a run without windows should get the header only: %q %v", empty.String(), err)
	}
	a, out, errb, _ := testApp(t)
	if code := a.writeRunOutputs([]outputTarget{{"-o", "csv:steps", "-"}}, fr); code != ExitOK || !strings.HasPrefix(out.String(), "step,requests,failed,skipped") || !strings.Contains(out.String(), "'=login") {
		t.Errorf("csv:steps exit %d: %q %s", code, out.String(), errb.String())
	}
	if code := a.writeRunOutputs([]outputTarget{{"-o", "csv:steps", "-"}}, models.FinalResult{}); code != ExitRunFailed || !strings.Contains(errb.String(), "scenario runs") {
		t.Errorf("csv:steps without steps: exit %d, %q", code, errb.String())
	}
}

// -d shorter than a config file's ramp clamps the ramp with a note instead
// of refusing the run; an explicit --ramp is left for validation to refuse.
func TestShortDurationClampsConfigRamp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.yaml")
	if err := os.WriteFile(path, []byte("url: https://api.example.com/\nrequestsPerSecond: 50\ndurationSeconds: 60\nrampUpSeconds: 20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o, err := parseRunArgs([]string{"-f", path, "-d", "3s"})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, notes, err := o.testConfig(func(string) string { return "" })
	if err != nil || cfg.RampUpSeconds != 3 || cfg.DurationSeconds != 3 || !strings.Contains(strings.Join(notes, " "), "ramping over the whole 3s") {
		t.Fatalf("cfg ramp %d dur %d notes %v err %v", cfg.RampUpSeconds, cfg.DurationSeconds, notes, err)
	}
	o, _ = parseRunArgs([]string{"https://api.example.com/", "-r", "50", "-d", "3s", "--ramp", "10s"})
	if cfg, _, _, _ := o.testConfig(func(string) string { return "" }); cfg.RampUpSeconds != 10 {
		t.Fatalf("an explicit --ramp was changed to %d (validation refuses it later)", cfg.RampUpSeconds)
	}
}

// -o is repeatable: every file is written, not just the last one given.
// Two outputs to stdout stay refused.
func TestRepeatedOutputWritesEveryFile(t *testing.T) {
	o, err := parseRunArgs([]string{"https://api.example.com/", "-o", "r.json", "-o", "r.md", "--output", "r.html"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.outputTargets()
	var formats []string
	for _, x := range got {
		formats = append(formats, x.format+":"+x.path)
	}
	if err != nil || strings.Join(formats, " ") != "json:r.json md:r.md html:r.html" {
		t.Fatalf("targets %v, err %v", formats, err)
	}
	o, _ = parseRunArgs([]string{"https://api.example.com/", "-o", "json", "-o", "md"})
	if _, err := o.outputTargets(); err == nil || !strings.Contains(err.Error(), "only one output can go to stdout") {
		t.Fatalf("two -o formats to stdout: %v", err)
	}
	// one file named twice is written once; two formats into one file are refused
	o, _ = parseRunArgs([]string{"https://api.example.com/", "-o", "r.json", "--json", "./r.json", "-o", "r.md"})
	if got, err := o.outputTargets(); err != nil || len(got) != 2 {
		t.Fatalf("same file twice: %v %v", got, err)
	}
	o, _ = parseRunArgs([]string{"https://api.example.com/", "--json", "out", "--md", "out"})
	if _, err := o.outputTargets(); err == nil || !strings.Contains(err.Error(), "--json out and --md out write to the same file") {
		t.Fatalf("two formats into one file: %v", err)
	}
	srv := target(t)
	dir := t.TempDir()
	j, m := filepath.Join(dir, "r.json"), filepath.Join(dir, "r.md")
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{srv.URL, "--allow-private", "--no-live", "-n", "5", "-c", "1", "-q", "-o", j, "-o", m}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	for _, p := range []string{j, m} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s not written: %v", p, err)
		}
	}
}

// The per-step table of a run without steps is refused before any load is
// sent (exit 2), not after the whole run (it was exit 3 at the end).
func TestStepsCSVRefusedBeforeASingleRequestRun(t *testing.T) {
	srv := target(t)
	for _, o := range []string{"csv:steps", "r.steps.csv"} {
		a, _, errb, _ := testApp(t)
		start := time.Now()
		if code := a.Main([]string{srv.URL, "--allow-private", "--no-live", "-d", "30s", "-o", o}); code != ExitUsage {
			t.Errorf("-o %s: exit %d, want %d: %s", o, code, ExitUsage, errb)
		}
		if time.Since(start) > 10*time.Second || !strings.Contains(errb.String(), "per-step table is for scenario runs") {
			t.Errorf("-o %s: took %v: %s", o, time.Since(start), errb)
		}
	}
}

// -d 0 ran the default 10 s, and --body-limit without --once was ignored
// while the whole load test ran.
func TestZeroDurationAndStrayBodyLimit(t *testing.T) {
	usage(t, "-d must be at least 1s", "https://api.example.com/", "-d", "0")
	usage(t, "-d must be at least 1s", "https://api.example.com/", "-d", "0s")
	usage(t, "--body-limit goes with --once", "https://api.example.com/", "--body-limit", "10")
	usage(t, "--body-limit must be 0", "https://api.example.com/", "--once", "--body-limit", "-1")
}
