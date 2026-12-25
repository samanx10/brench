package cli

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func writeConfig(t *testing.T, cfg models.TestConfig) string {
	t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return writeFile(t, "brench.json", string(b))
}

// tls, http and connection in a config file configure the run like the
// flags; the JSON report keeps only the file names.
func TestConfigFileClientOptions(t *testing.T) {
	var protos sync2
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { protos.add(r.Proto) }))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	srv.StartTLS()
	defer srv.Close()
	ca := writeCertPEM(t, srv)
	cert, key := clientCert(t)

	cfg := models.TestConfig{URL: srv.URL, Workers: 2, DurationSeconds: 5, TimeoutSeconds: 5,
		TLS:        &models.TLSOptions{CAFile: ca, CertFile: cert, KeyFile: key, MinVersion: "1.2"},
		HTTP:       &models.HTTPOptions{Version: "1.1"},
		Connection: &models.ConnectionOptions{MaxConns: 2, ConnectTimeoutMs: 2000},
	}
	fr, code, errs := runJSON(t, "-f", writeConfig(t, cfg), "-n", "6")
	if code != ExitOK || fr.Metrics.SuccessfulRequests != 6 || protos.has("HTTP/2.0") {
		t.Fatalf("exit %d, %d ok, protocols %v: %v %s", code, fr.Metrics.SuccessfulRequests, protos.list(), fr.Errors, errs)
	}
	if c := fr.Test.Config.TLS; c == nil || c.CAFile != "ca.pem" || c.KeyFile != "client-key.pem" {
		t.Fatalf("report tls = %+v, want base names only", fr.Test.Config.TLS)
	}

	// Flags win over the file, field by field: --http2 beats http.version.
	protos.reset()
	fr, _, errs = runJSON(t, "-f", writeConfig(t, cfg), "-n", "4", "--http2")
	if fr.Metrics.SuccessfulRequests != 4 || protos.has("HTTP/1.1") {
		t.Fatalf("--http2 over the file: %d ok, protocols %v %s", fr.Metrics.SuccessfulRequests, protos.list(), errs)
	}
	// -k on the command line drops the file's CA instead of failing.
	fr, _, errs = runJSON(t, "-f", writeConfig(t, cfg), "-n", "2", "-k")
	if fr.Metrics.SuccessfulRequests != 2 {
		t.Fatalf("-k over tls.caFile: %d ok %s", fr.Metrics.SuccessfulRequests, errs)
	}
	// --disable-keepalive drops the file's maxConns.
	fr, _, errs = runJSON(t, "-f", writeConfig(t, cfg), "-n", "2", "--disable-keepalive")
	if fr.Metrics.SuccessfulRequests != 2 {
		t.Fatalf("--disable-keepalive over connection.maxConns: %d ok %s", fr.Metrics.SuccessfulRequests, errs)
	}

	bad := cfg
	bad.HTTP = &models.HTTPOptions{Version: "3"}
	usage(t, "http.version", "-f", writeConfig(t, bad), "--allow-private")
	bad = cfg
	bad.TLS = &models.TLSOptions{CertFile: cert}
	bad.URL = srv.URL
	usage(t, "tls.certFile", "-f", writeConfig(t, bad), "--allow-private", "--agents", "127.0.0.1:1")
}

func TestConfigFileClientOptionsTypos(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("url: https://example.com/\ntls:\n  insecrue: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadConfigFile(p)
	if err == nil || !strings.Contains(err.Error(), `did you mean "insecure"`) {
		t.Fatalf("typo: %v", err)
	}
}

// --agents: tls.caFile is read on the controller and travels as tls.caPem.
func TestInlineClientFilesForAgents(t *testing.T) {
	ca := writeFile(t, "ca.pem", "-----BEGIN CERTIFICATE-----\nAA==\n-----END CERTIFICATE-----\n")
	in := models.TestConfig{TLS: &models.TLSOptions{CAFile: ca, SNI: "x"}}
	out, err := inlineClientFiles(in)
	if err != nil {
		t.Fatal(err)
	}
	if out.TLS.CAFile != "" || !strings.Contains(out.TLS.CAPEM, "BEGIN CERTIFICATE") || out.TLS.SNI != "x" {
		t.Fatalf("inlined tls = %+v", *out.TLS)
	}
	if in.TLS.CAFile != ca {
		t.Fatal("inlining changed the caller's config")
	}
}

// With --agents the TLS and connection flags become the config's sections,
// flags winning over the file; --cacert is read here into tls.caPem.
func TestClientFlagsForAgents(t *testing.T) {
	ca := writeFile(t, "flagca.pem", "-----BEGIN CERTIFICATE-----\nBB==\n-----END CERTIFICATE-----\n")
	o, err := parseRunArgs([]string{"https://api.example.com/", "--cacert", ca, "--sni", "api.internal", "--tls-min", "1.3", "--http1",
		"--resolve", "api.example.com:443:203.0.113.7", "--connect-timeout", "1500ms", "--max-conns", "4"})
	if err != nil {
		t.Fatal(err)
	}
	file := models.TestConfig{TLS: &models.TLSOptions{SNI: "from-file", MinVersion: "1.2"}, Connection: &models.ConnectionOptions{ConnectTo: []string{"a:1:b:2"}}}
	out, err := o.withClientFlags(file)
	if err != nil {
		t.Fatal(err)
	}
	if out.TLS == nil || out.TLS.SNI != "api.internal" || out.TLS.MinVersion != "1.3" || out.TLS.CAFile != "" || !strings.Contains(out.TLS.CAPEM, "BB==") {
		t.Fatalf("tls %+v", out.TLS)
	}
	if out.HTTP == nil || out.HTTP.Version != "1.1" {
		t.Fatalf("http %+v", out.HTTP)
	}
	n := out.Connection
	if n == nil || len(n.Resolve) != 1 || len(n.ConnectTo) != 1 || n.ConnectTimeoutMs != 1500 || n.MaxConns != 4 {
		t.Fatalf("connection %+v", n)
	}
	// No client flag: the config is unchanged.
	o, _ = parseRunArgs([]string{"https://api.example.com/"})
	if out, _ := o.withClientFlags(file); out.TLS != file.TLS || out.HTTP != nil {
		t.Fatal("no flags changed the config")
	}
}
