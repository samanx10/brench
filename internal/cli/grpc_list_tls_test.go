package cli

import (
	"crypto/tls"
	"encoding/pem"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/prototarget"
)

// grpc --list trusts a private CA with --cacert (it refused the flag before).
func TestGRPCListCACert(t *testing.T) {
	hs := httptest.NewUnstartedServer(nil)
	hs.StartTLS()
	cert := hs.TLS.Certificates
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: hs.Certificate().Raw})
	hs.Close()

	s, err := prototarget.NewGRPCServer(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := tls.NewListener(raw, &tls.Config{Certificates: cert, NextProtos: []string{"h2"}, MinVersion: tls.VersionTLS12})
	go func() { _ = s.Serve(ln) }()
	defer s.Stop()
	addr := ln.Addr().String()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"grpc", addr, "--list", "--allow-private", "--cacert", ca}); code != ExitOK {
		t.Fatalf("--cacert: exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "brench.target.Target/Echo") {
		t.Errorf("list:\n%s", out.String())
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"grpc", addr, "--list", "--allow-private"}); code != ExitRunFailed {
		t.Errorf("untrusted certificate: exit %d %s", code, errb.String())
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"grpc", addr, "--list", "--allow-private", "--plaintext", "--cacert", ca}); code != ExitUsage || !strings.Contains(errb.String(), "plaintext") {
		t.Errorf("--plaintext with --cacert: exit %d %s", code, errb.String())
	}
}
