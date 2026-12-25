package cli

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDoctorReachable(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}
	cases := []struct {
		name    string
		pr      probeResult
		private bool
		allow   bool
		offline bool
		status  string
		want    string
	}{
		{"ok", probeResult{connect: time.Millisecond, tlsVersion: "TLS 1.3", alpn: "h2", certDays: 90, status: 200, ttfb: 5 * time.Millisecond}, false, false, false, docOK, "GET answered 200"},
		{"refused", probeResult{connectErr: refused}, false, false, false, docFail, "connection refused"},
		{"tls", probeResult{tlsErr: errors.New("x509: certificate signed by unknown authority")}, false, false, false, docFail, "TLS handshake failed"},
		{"not http", probeResult{httpErr: errors.New("malformed HTTP response")}, false, false, false, docFail, "the GET failed"},
		{"auth", probeResult{status: 401}, false, false, false, docWarn, "401"},
		{"missing", probeResult{status: 404}, false, false, false, docWarn, "404"},
		{"server error", probeResult{status: 503}, false, false, false, docWarn, "503"},
		{"redirect", probeResult{status: 301}, false, false, false, docInfo, "301"},
		{"cert expiring", probeResult{tlsVersion: "TLS 1.2", certDays: 3, status: 200}, false, false, false, docWarn, "TLS 1.2"},
		{"private not allowed", probeResult{}, true, false, false, docInfo, "not contacted"},
		{"private allowed", probeResult{status: 200}, true, true, false, docOK, "GET answered 200"},
		{"offline", probeResult{}, false, false, true, docInfo, "--offline"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := fakeDoctorEnv()
			called := false
			env.probe = func(string, bool) probeResult { called = true; return tc.pr }
			c := checkReachable(env, "https://api.example.com/", tc.private, tc.allow, tc.offline)
			if c.Status != tc.status || !strings.Contains(c.Finding+" "+c.Advice, tc.want) {
				t.Fatalf("got %s %q / %q, want %s containing %q", c.Status, c.Finding, c.Advice, tc.status, tc.want)
			}
			if (tc.private && !tc.allow || tc.offline) && called {
				t.Fatal("contacted a target it must not")
			}
		})
	}
}

func TestDoctorNetErrorsHideAddresses(t *testing.T) {
	err := errors.New("dial tcp 10.1.2.3:8080: connectex: no route; also [fe80::1%eth0]:80")
	s := plainNetError(err)
	if strings.Contains(s, "10.1.2.3") || strings.Contains(s, "fe80") {
		t.Fatalf("address leaked: %s", s)
	}
}

func TestDoctorProxyNamesOnly(t *testing.T) {
	env := fakeDoctorEnv()
	env.getenv = func(k string) string {
		if k == "HTTPS_PROXY" {
			return "http://user:secret@proxy.corp:3128"
		}
		return ""
	}
	c := checkProxy(env)
	if c.Status != docInfo || !strings.Contains(c.Finding, "HTTPS_PROXY") || strings.Contains(c.Finding+c.Advice, "secret") {
		t.Fatalf("%+v", c)
	}
	if c := checkProxy(fakeDoctorEnv()); c.Status != docOK {
		t.Fatalf("no proxy: %+v", c)
	}
}

func linuxFiles(files map[string]string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if s, ok := files[p]; ok {
			return []byte(s), nil
		}
		return nil, os.ErrNotExist
	}
}

func TestDoctorMachineAndBattery(t *testing.T) {
	env := fakeDoctorEnv()
	env.readFile = linuxFiles(map[string]string{
		"/.dockerenv":                         "",
		"/sys/fs/cgroup/cpu.max":              "200000 100000\n",
		"/sys/class/power_supply/BAT0/status": "Discharging\n",
	})
	si := readSysInfo(env)
	if c := checkVirtualization(env, si); c.Status != docWarn || !strings.Contains(c.Finding, "container") || !strings.Contains(c.Finding, "2.0 CPUs (of 8)") {
		t.Fatalf("quota: %+v", c)
	}
	if c := checkBattery(si); c.Status != docWarn {
		t.Fatalf("battery: %+v", c)
	}

	env.readFile = linuxFiles(map[string]string{
		"/sys/class/dmi/id/sys_vendor":   "QEMU",
		"/sys/class/dmi/id/product_name": "Standard PC (Q35 + ICH9, 2009)",
	})
	si = readSysInfo(env)
	if c := checkVirtualization(env, si); c.Status != docInfo || !strings.Contains(c.Finding, "virtual machine (QEMU)") {
		t.Fatalf("vm: %+v", c)
	}
	if c := checkBattery(si); c.Status != docOK {
		t.Fatalf("no battery: %+v", c)
	}

	win := fakeDoctorEnv()
	win.goos = "windows"
	win.run = func(name string, args ...string) (string, error) {
		if name == "powershell" {
			return "vendor=Microsoft Corporation\r\nmodel=Virtual Machine\r\nbattery=2\r\n", nil
		}
		return "", errors.New("no")
	}
	si = readSysInfo(win)
	if c := checkVirtualization(win, si); c.Status != docInfo || !strings.Contains(c.Finding, "Virtual Machine") {
		t.Fatalf("windows vm: %+v", c)
	}
	if c := checkBattery(si); c.Status != docOK || !strings.Contains(c.Finding, "mains") {
		t.Fatalf("windows battery: %+v", c)
	}

	mac := fakeDoctorEnv()
	mac.goos = "darwin"
	mac.run = func(name string, args ...string) (string, error) {
		if name == "pmset" {
			return "Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1)\t80%; discharging", nil
		}
		return "0\n", nil
	}
	if c := checkBattery(readSysInfo(mac)); c.Status != docWarn {
		t.Fatalf("mac battery: %+v", c)
	}
}

func TestDoctorExitCodeOnFailure(t *testing.T) {
	old := doctorEnvFor
	defer func() { doctorEnvFor = old }()
	env := fakeDoctorEnv()
	env.probe = func(string, bool) probeResult {
		return probeResult{connectErr: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	}
	doctorEnvFor = func() doctorEnv { return env }
	var out, errb bytes.Buffer
	a := &App{stdout: &out, stderr: &errb, getenv: func(string) string { return "" }, isTTY: func(io.Writer) bool { return false }}
	if code := a.Main([]string{"doctor", "https://api.example.com/"}); code != ExitAssertions {
		t.Fatalf("exit %d, want %d\n%s", code, ExitAssertions, out.String())
	}
	if !strings.Contains(out.String(), "FAIL") || !strings.Contains(out.String(), "failed (reachable)") {
		t.Fatalf("output:\n%s", out.String())
	}
	out.Reset()
	if code := a.Main([]string{"doctor", "https://api.example.com/", "--offline"}); code != ExitOK {
		t.Fatalf("--offline exit %d\n%s", code, out.String())
	}
}

// A loopback connect takes well under a millisecond: doctor shows it, not
// "0 ms".
func TestShortMsSubMillisecond(t *testing.T) {
	for d, want := range map[time.Duration]string{
		210 * time.Microsecond: "0.210 ms",
		0:                      "under 0.001 ms",
		12 * time.Millisecond:  "12.0 ms",
	} {
		if got := shortMs(d); got != want {
			t.Errorf("shortMs(%v) = %q, want %q", d, got, want)
		}
	}
}
