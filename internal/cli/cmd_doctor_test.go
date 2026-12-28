package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/clock"
)

// fakeDoctorEnv is a quiet, healthy Linux box; tests change one thing each.
func fakeDoctorEnv() doctorEnv {
	files := map[string]string{
		"/proc/sys/net/ipv4/ip_local_port_range":                           "32768\t60999\n",
		"/sys/devices/system/clocksource/clocksource0/current_clocksource": "tsc\n",
		"/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor":            "performance\n",
	}
	return doctorEnv{
		goos: "linux", numCPU: 8, gomaxprocs: 8, goVersion: "go1.27.3",
		brench: "brench v0.2.0 (commit abc123, go1.27.3, linux/amd64)",
		build:  &debug.BuildInfo{},
		readFile: func(p string) ([]byte, error) {
			if s, ok := files[p]; ok {
				return []byte(s), nil
			}
			return nil, os.ErrNotExist
		},
		run:       func(string, ...string) (string, error) { return "", errors.New("no tools") },
		lookupIP:  func(string) ([]net.IP, error) { return []net.IP{net.ParseIP("93.184.216.34")}, nil },
		fdLimit:   func() (uint64, uint64, error) { return 1 << 20, 1 << 20, nil },
		clockStep: func() time.Duration { return 100 * time.Nanosecond },
		getenv:    func(string) string { return "" },
		probe: func(string, bool) probeResult {
			return probeResult{connect: 3 * time.Millisecond, tlsVersion: "TLS 1.3", alpn: "h2", certDays: 60, status: 200, ttfb: 9 * time.Millisecond}
		},
	}
}

func checkByName(t *testing.T, rep DoctorReport, name string) DoctorCheck {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %q check in %+v", name, rep.Checks)
	return DoctorCheck{}
}

func TestDoctorHealthyMachine(t *testing.T) {
	rep := runDoctor(fakeDoctorEnv(), "https://example.com/")
	if rep.Summary[docWarn] != 0 {
		t.Fatalf("healthy box warned: %+v", rep.Checks)
	}
	want := []string{"build", "cpus", "open-files", "ephemeral-ports", "time-wait", "clock", "power", "battery", "machine", "proxy", "target", "reachable"}
	if len(rep.Checks) != len(want) {
		t.Fatalf("checks %+v", rep.Checks)
	}
	for i, n := range want {
		if rep.Checks[i].Name != n {
			t.Fatalf("check %d = %q, want %q", i, rep.Checks[i].Name, n)
		}
	}
	if pc := checkByName(t, rep, "ephemeral-ports"); !strings.Contains(pc.Finding, "28232 ephemeral ports (32768-60999)") {
		t.Fatalf("ports: %s", pc.Finding)
	}
	if tw := checkByName(t, rep, "time-wait"); !strings.Contains(tw.Finding, "470 new connections/s") {
		t.Fatalf("time-wait: %s", tw.Finding)
	}
	if !strings.HasPrefix(rep.Verdict, "Nothing here") {
		t.Fatalf("verdict %q", rep.Verdict)
	}
}

func TestDoctorWarnings(t *testing.T) {
	env := fakeDoctorEnv()
	env.gomaxprocs = 2
	env.fdLimit = func() (uint64, uint64, error) { return 1024, 4096, nil }
	env.readFile = func(p string) ([]byte, error) {
		switch p {
		case "/proc/sys/net/ipv4/ip_local_port_range":
			return []byte("60000 61000"), nil
		case "/sys/devices/system/clocksource/clocksource0/current_clocksource":
			return []byte("hpet"), nil
		case "/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor":
			return []byte("powersave"), nil
		}
		return nil, os.ErrNotExist
	}
	env.build = &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "-race", Value: "true"}}}
	rep := runDoctor(env, "")
	for _, n := range []string{"build", "cpus", "open-files", "ephemeral-ports", "clock", "power"} {
		c := checkByName(t, rep, n)
		if c.Status != docWarn || c.Advice == "" {
			t.Errorf("%s: status %s advice %q, want a warning with advice", n, c.Status, c.Advice)
		}
	}
	if of := checkByName(t, rep, "open-files"); !strings.Contains(of.Advice, "ulimit -n 4096") {
		t.Errorf("open-files advice %q", of.Advice)
	}
	if !strings.Contains(rep.Verdict, "6 warnings") {
		t.Errorf("verdict %q", rep.Verdict)
	}
}

func TestDoctorTargetClassification(t *testing.T) {
	env := fakeDoctorEnv()
	env.lookupIP = func(h string) ([]net.IP, error) {
		switch h {
		case "localhost":
			return []net.IP{net.ParseIP("::1"), net.ParseIP("127.0.0.1")}, nil
		case "lan.example":
			return []net.IP{net.ParseIP("192.168.1.10")}, nil
		}
		return nil, errors.New("no such host")
	}
	cases := map[string]string{
		"http://localhost:8080/": docWarn,
		"http://127.0.0.1/":      docWarn,
		"http://[::1]:9/":        docWarn,
		"http://lan.example/":    docInfo,
		"https://8.8.8.8/":       docOK,
		"http://nope.invalid/":   docFail, // brench run would fail the same way
	}
	for u, want := range cases {
		c := checkTarget(env, u)
		if c.Status != want {
			t.Errorf("%s: %s (%s), want %s", u, c.Status, c.Finding, want)
		}
	}
	if c := checkTarget(env, "http://localhost/"); !strings.Contains(c.Finding, "loopback") || !strings.Contains(c.Advice, "--allow-private") {
		t.Errorf("loopback check: %+v", c)
	}
	// The CPU-pinning advice is the running OS's own: taskset is Linux only.
	for goos, want := range map[string]string{"linux": "taskset -c 0-3", "windows": "start /affinity 0F", "darwin": "another machine;"} {
		e := env
		e.goos = goos
		c := checkTarget(e, "http://127.0.0.1/")
		if !strings.Contains(c.Advice, want) || (goos != "linux" && strings.Contains(c.Advice, "taskset")) {
			t.Errorf("%s: advice %q, want %q", goos, c.Advice, want)
		}
	}
	// Never print the resolved address (local IPs are personal data).
	if c := checkTarget(env, "http://lan.example/"); strings.Contains(c.Finding+c.Advice, "192.168") {
		t.Errorf("leaked IP: %+v", c)
	}
}

func TestParsePortRange(t *testing.T) {
	netsh := "\r\nProtocol tcp Dynamic Port Range\r\n---------------------------------\r\nStart Port      : 49152\r\nNumber of Ports : 16384\r\n"
	if f, n, ok := parsePortRange("windows", netsh); !ok || f != 49152 || n != 16384 {
		t.Errorf("netsh: %d %d %v", f, n, ok)
	}
	if f, n, ok := parsePortRange("darwin", "49152\n65535\n"); !ok || f != 49152 || n != 16384 {
		t.Errorf("sysctl: %d %d %v", f, n, ok)
	}
	for _, bad := range []string{"", "garbage", "5 4", "1 2 3"} {
		if _, _, ok := parsePortRange("linux", bad); ok {
			t.Errorf("parsed %q", bad)
		}
	}
	if _, _, ok := parsePortRange("windows", "Start Port: x"); ok {
		t.Error("parsed bad netsh output")
	}
}

func TestDoctorWindowsAndDarwin(t *testing.T) {
	env := fakeDoctorEnv()
	env.goos = "windows"
	env.fdLimit = func() (uint64, uint64, error) { return 0, 0, errFDNotApplicable }
	env.run = func(name string, args ...string) (string, error) {
		switch name {
		case "netsh":
			return "Start Port      : 49152\r\nNumber of Ports : 16384\r\n", nil
		case "powercfg":
			return "Power Scheme GUID: 381b4222-f694-41f0-9685-ff5bb260df2e  (Balanced)\r\n", nil
		}
		return "", errors.New("unexpected " + name)
	}
	rep := runDoctor(env, "")
	if c := checkByName(t, rep, "open-files"); c.Status != docInfo {
		t.Errorf("windows open-files %+v", c)
	}
	if c := checkByName(t, rep, "power"); c.Status != docWarn || !strings.Contains(c.Finding, "Balanced") {
		t.Errorf("windows power %+v", c)
	}
	if c := checkByName(t, rep, "time-wait"); !strings.Contains(c.Finding, "136 new connections/s") {
		t.Errorf("windows time-wait %+v", c)
	}

	env.goos = "darwin"
	env.run = func(name string, args ...string) (string, error) {
		if name == "pmset" {
			return "System-wide power settings:\n lowpowermode         1\n", nil
		}
		return "", errors.New("no sysctl")
	}
	rep = runDoctor(env, "")
	if c := checkByName(t, rep, "power"); c.Status != docWarn {
		t.Errorf("darwin low power %+v", c)
	}
	if c := checkByName(t, rep, "ephemeral-ports"); c.Status != docUnknown {
		t.Errorf("darwin ports %+v", c)
	}
	if c := checkByName(t, rep, "clock"); c.Status != docOK {
		t.Errorf("darwin clock %+v", c)
	}
}

func TestDoctorClockResolution(t *testing.T) {
	env := fakeDoctorEnv()
	env.goos = "darwin"
	for step, want := range map[time.Duration]string{
		100 * time.Nanosecond:  docOK,
		15 * time.Microsecond:  docInfo,
		500 * time.Microsecond: docWarn,
		0:                      docUnknown,
	} {
		env.clockStep = func() time.Duration { return step }
		if c := checkClock(env); c.Status != want {
			t.Errorf("step %s: %s, want %s", step, c.Status, want)
		}
	}
}

// On Windows doctor reports the clock internal/clock chose, not a fresh
// time.Now probe: latency is timed with QueryPerformanceCounter.
func TestDoctorWindowsClock(t *testing.T) {
	env := fakeDoctorEnv()
	env.goos = "windows"
	env.clockStep = func() time.Duration { return 500 * time.Microsecond } // must be ignored
	step := 332 * time.Microsecond
	for _, tc := range []struct {
		in     clock.Info
		status string
		has    string
	}{
		{clock.Info{Source: "qpc", RuntimeStep: step, Reason: "time.Now's monotonic step is 332µs; using QueryPerformanceCounter (10000000 Hz)"}, docOK, "QueryPerformanceCounter (0.1 µs steps); Go's runtime clock steps 0.332 ms here"},
		{clock.Info{Source: "runtime", RuntimeStep: step, Reason: "forced by BRENCH_CLOCK=runtime"}, docWarn, "clock forced to the runtime clock, which steps 0.332 ms"},
		{clock.Info{Source: "runtime", RuntimeStep: step, Reason: "QueryPerformanceCounter unavailable (boom); latencies are quantized to the runtime clock step"}, docWarn, "QueryPerformanceCounter unavailable (boom)"},
		{clock.Info{Source: "runtime", RuntimeStep: time.Microsecond, Reason: "time.Now's monotonic step is 1µs, fine enough"}, docOK, "fine enough"},
	} {
		env.clock = tc.in
		c := checkClock(env)
		if c.Status != tc.status || !strings.Contains(c.Finding, tc.has) {
			t.Errorf("%+v: got %s %q, want %s containing %q", tc.in, c.Status, c.Finding, tc.status, tc.has)
		}
	}
}

func TestDoctorCommandJSONAndArgs(t *testing.T) {
	var out, errb bytes.Buffer
	a := &App{stdout: &out, stderr: &errb, getenv: func(string) string { return "" }, isTTY: func(io.Writer) bool { return false }}
	if code := a.Main([]string{"doctor", "--json"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var rep map[string]any
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out.String())
	}
	for _, k := range []string{"schema", "os", "arch", "checks", "summary", "verdict"} {
		if _, ok := rep[k]; !ok {
			t.Errorf("missing %q", k)
		}
	}
	if rep["schema"] != "brench.doctor/v1" {
		t.Errorf("schema %v", rep["schema"])
	}
	checks := rep["checks"].([]any)
	for _, c := range checks {
		m := c.(map[string]any)
		switch m["status"] {
		case docOK, docWarn, docInfo, docUnknown:
		default:
			t.Errorf("bad status in %v", m)
		}
		if m["name"] == "" || m["finding"] == "" {
			t.Errorf("empty name/finding in %v", m)
		}
	}

	for _, bad := range [][]string{{"doctor", "example.com"}, {"doctor", "http://a/", "http://b/"}, {"doctor", "--bogus"}} {
		errb.Reset()
		if code := a.Main(bad); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", bad, code, ExitUsage)
		}
	}
	errb.Reset()
	a.Main([]string{"doctor", "example.com"})
	if !strings.Contains(errb.String(), "include the scheme") {
		t.Errorf("bad URL error should say what to do: %q", errb.String())
	}

	out.Reset()
	if code := a.Main([]string{"doctor", "http://127.0.0.1:18200/"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	s := out.String()
	if !strings.Contains(s, "loopback") || !strings.Contains(s, "WARN") || !strings.Contains(s, "warning") {
		t.Fatalf("human output:\n%s", s)
	}
}

func TestDoctorBuildNamesTheBinary(t *testing.T) {
	env := fakeDoctorEnv()
	c := checkBuild(env)
	if c.Status != docOK || c.Finding != env.brench {
		t.Fatalf("build check = %+v, want ok with the buildinfo line %q", c, env.brench)
	}
	env.build = &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "-race", Value: "true"}}}
	if c := checkBuild(env); c.Status != docWarn || !strings.Contains(c.Finding, "-race") {
		t.Fatalf("race build = %+v, want a -race warning", c)
	}
}

// On a terminal the findings wrap under their own column instead of
// breaking mid-word at the edge, and doctor ends with the next command.
func TestDoctorWrapsAndSaysWhatNext(t *testing.T) {
	rep := runDoctor(fakeDoctorEnv(), "http://127.0.0.1:18200/")
	var b strings.Builder
	writeDoctor(&b, rep, 59, "http://127.0.0.1:18200/")
	s := b.String()
	for _, l := range strings.Split(s, "\n") {
		if len([]rune(l)) > 59 && !strings.HasPrefix(l, "  brench ") {
			t.Errorf("line wider than 59: %q", l)
		}
	}
	if !strings.Contains(s, "Next, if the server is yours, contact it once:\n  brench doctor http://127.0.0.1:18200/ --allow-private\n") {
		t.Errorf("no next step for a loopback target:\n%s", s)
	}
	var flat strings.Builder
	writeDoctor(&flat, rep, 0, "")
	for _, c := range rep.Checks {
		if !strings.Contains(flat.String(), c.Finding) {
			t.Errorf("without a width each finding stays on one line: %q", c.Finding)
		}
	}
	if !strings.Contains(flat.String(), "Next: brench doctor URL checks a target too") {
		t.Errorf("no next step without a target:\n%s", flat.String())
	}
	one := DoctorReport{Checks: []DoctorCheck{{Name: "target", Status: docOK}, {Name: "reachable", Status: docOK, Finding: "connected in 2 ms"}}}
	if got := doctorNext(one, "https://api.example.com/?a=1&b=2"); got != "Next, a first benchmark (10 connections for 10 s):\n  brench 'https://api.example.com/?a=1&b=2'" {
		t.Errorf("next for a reachable public target: %q", got)
	}
}
