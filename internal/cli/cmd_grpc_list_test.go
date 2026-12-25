package cli

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/prototarget"
)

func TestGRPCList(t *testing.T) {
	s, err := prototarget.NewGRPCServer(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	defer s.Stop()
	addr := ln.Addr().String()

	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"grpc", addr, "--list", "--plaintext", "--allow-private", "-H", "x-token: secret-value"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	got := out.String()
	for _, want := range []string{"brench.target.Target/Echo", "unary", " -> ", "methods. Run one with: brench grpc " + addr + " --method "} {
		if !strings.Contains(got, want) {
			t.Errorf("list lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "secret-value") {
		t.Error("metadata value printed")
	}

	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"grpc", addr, "--list", "--plaintext"}); code != ExitRunFailed || !strings.Contains(errb.String(), "allow-private") {
		t.Errorf("private target without --allow-private: exit %d %s", code, errb.String())
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"grpc", addr, "--list", "-d", "3s"}); code != ExitUsage || !strings.Contains(errb.String(), "does not apply to --list") {
		t.Errorf("run flag with --list: exit %d %s", code, errb.String())
	}
}
