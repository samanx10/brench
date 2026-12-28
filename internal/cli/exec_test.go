package cli

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHelperServer is not a test: --exec tests start the test binary with
// BRENCH_TEST_HELPER_ADDR set to make it the server under test.
func TestHelperServer(t *testing.T) {
	addr := os.Getenv("BRENCH_TEST_HELPER_ADDR")
	if addr == "" {
		t.Skip("helper process only")
	}
	if os.Getenv("BRENCH_TEST_HELPER_FAIL") != "" {
		fmt.Println("helper: failing on purpose")
		os.Exit(3)
	}
	time.Sleep(200 * time.Millisecond) // not ready at once
	fmt.Println("helper: listening on", addr)
	err := http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	// A port that is taken must fail loudly, not end the helper with exit 0.
	fmt.Println("helper:", err)
	os.Exit(4)
}

type addrConn struct {
	net.Conn
	local, remote string
}

func (c addrConn) LocalAddr() net.Addr  { return fakeAddr(c.local) }
func (c addrConn) RemoteAddr() net.Addr { return fakeAddr(c.remote) }

type fakeAddr string

func (a fakeAddr) Network() string { return "tcp" }
func (a fakeAddr) String() string  { return string(a) }

// A loopback dial can connect to itself (TCP simultaneous open) when nothing
// listens on the port; readiness must not take that for the server.
func TestSelfConnectedIsNotReady(t *testing.T) {
	if !selfConnected(addrConn{local: "127.0.0.1:50000", remote: "127.0.0.1:50000"}) {
		t.Fatal("same local and remote address not seen as a self-connect")
	}
	if selfConnected(addrConn{local: "127.0.0.1:50001", remote: "127.0.0.1:50000"}) {
		t.Fatal("ordinary connection seen as a self-connect")
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func helperCommand() string {
	return fmt.Sprintf("%q -test.run=TestHelperServer -test.count=1", os.Args[0])
}

func TestExecStartsWaitsAndStops(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a process")
	}
	addr := freeAddr(t)
	t.Setenv("BRENCH_TEST_HELPER_ADDR", addr)
	log := filepath.Join(t.TempDir(), "server.log")
	a, out, errb, _ := loopApp(t, nil)
	code := a.Main([]string{"run", "http://" + addr + "/", "-c", "1", "-d", "1s", "-q", "--exec", helperCommand(), "--exec-log", log})
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	e := errb.String()
	for _, want := range []string{"loopback target is allowed", "exec: started", "exec: ready after", "exec: stopped pid"} {
		if !strings.Contains(e, want) {
			t.Errorf("stderr lacks %q:\n%s", want, e)
		}
	}
	if !strings.Contains(out.String(), "completed") {
		t.Errorf("no run: %s", out)
	}
	if b, _ := os.ReadFile(log); !strings.Contains(string(b), "helper: listening") {
		t.Errorf("log: %q", b)
	}
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		c.Close()
		t.Fatal("the server still answers after the run")
	}
	entries, _ := loadRunLog(a.getenv("STORE_PATH"))
	if len(entries) != 1 || !strings.Contains(strings.Join(entries[0].Meta.Args, " "), "--exec") {
		t.Fatalf("history: %+v", entries)
	}
}

func TestExecFailures(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a process")
	}
	addr := freeAddr(t)
	t.Setenv("BRENCH_TEST_HELPER_ADDR", addr)
	t.Setenv("BRENCH_TEST_HELPER_FAIL", "1")
	a, _, errb, _ := loopApp(t, nil)
	code := a.Main([]string{"run", "http://" + addr + "/", "-d", "1s", "--exec", helperCommand(), "--exec-log", filepath.Join(t.TempDir(), "l.log")})
	if code != ExitRunFailed || !strings.Contains(errb.String(), "exited before it was ready (exit code 3)") || !strings.Contains(errb.String(), "helper: failing on purpose") {
		t.Fatalf("exit %d: %s", code, errb)
	}
	errb.Reset()
	code = a.Main([]string{"run", "http://" + addr + "/", "-d", "1s", "--exec", "brench-no-such-program-xyz"})
	if code != ExitUsage || !strings.Contains(errb.String(), "not found") {
		t.Fatalf("missing program: %d %s", code, errb)
	}
	errb.Reset()
	old := readyPoll
	readyPoll = 10 * time.Millisecond
	t.Cleanup(func() { readyPoll = old })
	t.Setenv("BRENCH_TEST_HELPER_FAIL", "")
	code = a.Main([]string{"run", "http://" + addr + "/", "-d", "1s", "--exec", helperCommand(), "--wait-for", freeAddr(t), "--exec-timeout", "1s", "--exec-log", filepath.Join(t.TempDir(), "l.log")})
	if code != ExitRunFailed || !strings.Contains(errb.String(), "was not ready after 1s") {
		t.Fatalf("timeout: %d %s", code, errb)
	}
}

func TestVsExec(t *testing.T) {
	if testing.Short() {
		t.Skip("starts processes")
	}
	addr := freeAddr(t)
	t.Setenv("BRENCH_TEST_HELPER_ADDR", addr)
	a, _, errb, _ := loopApp(t, nil)
	// one server for both targets
	code := a.Main([]string{"vs", "http://" + addr + "/a", "http://" + addr + "/b", "--rounds", "3", "--round", "1s", "-c", "1", "-q", "--exec", helperCommand(), "--exec-log", filepath.Join(t.TempDir(), "s.log")})
	if code != ExitOK {
		t.Fatalf("vs --exec: %d %s", code, errb)
	}
	if !strings.Contains(errb.String(), "loopback targets are allowed") || !strings.Contains(errb.String(), "exec: stopped pid") {
		t.Errorf("stderr: %s", errb)
	}
}

// Two brench processes with --exec at once must not share a log file.
func TestExecLogPathPerProcess(t *testing.T) {
	p := execLogPath("server")
	if !strings.HasSuffix(p, fmt.Sprintf("server-%d.log", os.Getpid())) {
		t.Fatalf("log path %s does not name this process", p)
	}
	if execLogPath("server-a") == execLogPath("server-b") {
		t.Fatal("vs sides share a log")
	}
}
