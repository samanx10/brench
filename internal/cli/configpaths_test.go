package cli

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// A relative tls.caFile in a config file is read from the config file's
// directory, not the working directory (the test runs in internal/cli, and
// the config sits in a temp dir).
func TestConfigFileCAFileIsRelativeToTheConfig(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.TLS = &tls.Config{}
	srv.StartTLS()
	defer srv.Close()
	conf := filepath.Join(t.TempDir(), "conf")
	if err := os.MkdirAll(filepath.Join(conf, "certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(filepath.Join(conf, "certs", "ca.pem"), ca, 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(conf, "bench.yaml")
	body := "url: " + srv.URL + "\nworkers: 1\ndurationSeconds: 5\ntls:\n  caFile: certs/ca.pem\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	fr, code, errs := runJSON(t, "-f", cfgPath, "-n", "3")
	if code != ExitOK || fr.Metrics.SuccessfulRequests != 3 {
		t.Fatalf("exit %d, %d ok: %v %s", code, fr.Metrics.SuccessfulRequests, fr.Errors, errs)
	}
	if c := fr.Test.Config.TLS; c == nil || c.CAFile != "ca.pem" {
		t.Fatalf("report tls = %+v, want the base name only", fr.Test.Config.TLS)
	}
}

func TestResolveConfigPaths(t *testing.T) {
	dir := filepath.Join("some", "conf")
	abs, _ := filepath.Abs(filepath.Join("elsewhere", "ca.pem"))
	j := func(p ...string) string { return filepath.Join(append([]string{dir}, p...)...) }
	cfg := models.TestConfig{
		TLS:  &models.TLSOptions{CAFile: abs, CertFile: "client.pem", KeyFile: "keys/client-key.pem", CAPEM: "x"},
		GRPC: &models.GRPCConfig{Method: "a.B/C", Protoset: "svc.protoset", ProtoFiles: []string{"svc.proto", "sub/b.proto"}},
		Data: &models.DataSource{File: "data/users.csv"},
		Scenario: &models.Scenario{Steps: []models.Step{
			{URL: "http://x/"},
			{URL: "http://x/", Data: &models.DataSource{File: "ids.txt"}},
			{URL: "http://x/", Data: &models.DataSource{Rows: []map[string]string{{"a": "1"}}}},
		}},
	}
	orig := cfg.TLS.CertFile
	in := cfg
	resolveConfigPaths(&cfg, dir)
	if cfg.TLS.CAFile != abs {
		t.Errorf("absolute caFile changed: %s", cfg.TLS.CAFile)
	}
	if cfg.TLS.CertFile != j("client.pem") || cfg.TLS.KeyFile != j("keys", "client-key.pem") || cfg.TLS.CAPEM != "x" {
		t.Errorf("tls = %+v", cfg.TLS)
	}
	if in.TLS.CertFile != orig {
		t.Error("the caller's TLSOptions was modified")
	}
	g := cfg.GRPC
	if g.Protoset != j("svc.protoset") || !reflect.DeepEqual(g.ProtoFiles, []string{j("svc.proto"), j("sub", "b.proto")}) {
		t.Errorf("grpc = %+v", g)
	}
	// protoFiles without importPaths: imports resolve next to the config.
	if !reflect.DeepEqual(g.ImportPaths, []string{dir}) {
		t.Errorf("importPaths = %v, want [%s]", g.ImportPaths, dir)
	}
	if cfg.Data.File != j("data", "users.csv") || cfg.Scenario.Steps[1].Data.File != j("ids.txt") || cfg.Scenario.Steps[2].Data.File != "" {
		t.Errorf("data = %+v, steps %+v", cfg.Data, cfg.Scenario.Steps)
	}

	// Explicit import paths are resolved too; a config in the working
	// directory is left exactly as written.
	cfg = models.TestConfig{GRPC: &models.GRPCConfig{ProtoFiles: []string{"a.proto"}, ImportPaths: []string{"protos", "."}}}
	resolveConfigPaths(&cfg, dir)
	if !reflect.DeepEqual(cfg.GRPC.ImportPaths, []string{j("protos"), dir}) {
		t.Errorf("importPaths = %v", cfg.GRPC.ImportPaths)
	}
	cfg = models.TestConfig{GRPC: &models.GRPCConfig{ProtoFiles: []string{"a.proto"}}, TLS: &models.TLSOptions{CAFile: "ca.pem"}}
	resolveConfigPaths(&cfg, ".")
	if cfg.GRPC.ImportPaths != nil || cfg.TLS.CAFile != "ca.pem" {
		t.Errorf("dir . changed the config: %+v %+v", cfg.GRPC, cfg.TLS)
	}
}

// A .proto in the config's directory that imports a sibling compiles when
// brench runs from another directory.
func TestConfigFileProtoFilesAreRelativeToTheConfig(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "conf")
	if err := os.MkdirAll(conf, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"common.proto": "syntax = \"proto3\";\npackage t;\nmessage Ping { string s = 1; }\n",
		"svc.proto":    "syntax = \"proto3\";\npackage t;\nimport \"common.proto\";\nservice S { rpc Echo(Ping) returns (Ping); }\n",
		"bench.yaml":   "protocol: grpc\nurl: 127.0.0.1:1\nworkers: 1\ndurationSeconds: 1\ngrpc:\n  method: t.S/Echo\n  plaintext: true\n  protoFiles: [svc.proto]\n",
	}
	for n, c := range files {
		if err := os.WriteFile(filepath.Join(conf, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := LoadConfigFile(filepath.Join(conf, "bench.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := loadtest.InlineDescriptors(context.Background(), cfg)
	if err != nil {
		t.Fatalf("protos from the config directory: %v", err)
	}
	if len(in.GRPC.DescriptorSet) == 0 {
		t.Fatal("no descriptors compiled")
	}
}
