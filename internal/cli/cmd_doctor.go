package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/buildinfo"
	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/tui"
)

const doctorHelp = `Usage:
  brench doctor [URL] [flags]

Checks whether this machine can produce a trustworthy benchmark and says what
to change if not: open-file limit, ephemeral ports, CPUs and GOMAXPROCS,
clock source and resolution, power plan / CPU governor, battery, proxy
variables, container / VM, and how the binary was built.

With a URL it also resolves the host, says whether the target shares this
machine, and connects once: TCP, the TLS handshake for https (version, HTTP/2,
certificate expiry) and one GET, so a wrong port, a bad certificate or a 401
shows up before the benchmark does. Private and loopback targets are only
contacted with --allow-private. Nothing is changed and nothing else is sent.

Flags:
      --allow-private  let doctor connect to a private or loopback target
      --offline        do not connect to the target (only resolve it)
      --json           print the checks as JSON (fields: schema, os, arch,
                       checks [{name, status, finding, advice}], summary,
                       verdict)
      --no-color       accepted for consistency; doctor never prints ANSI
                       colours

Status: ok (fine), warn (fix it or the numbers may mislead), info (good to
know), unknown (could not be checked here), fail (a benchmark would fail:
the target does not resolve, refuses connections or fails TLS).
Exit code: 0 when nothing failed (warnings do not fail the command), 1 when a
check failed, 2 for bad arguments.

Examples:
  brench doctor
  brench doctor https://api.example.com/health
  brench doctor http://127.0.0.1:3000/ --allow-private
  brench doctor --offline --json | jq '.checks[] | select(.status != "ok")'
`

// Doctor statuses.
const (
	docOK      = "ok"
	docWarn    = "warn"
	docInfo    = "info"
	docUnknown = "unknown"
)

// DoctorCheck is one finding. Advice is what to do next ("" when nothing).
type DoctorCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // ok | warn | info | unknown
	Finding string `json:"finding"`
	Advice  string `json:"advice,omitempty"`
}

// DoctorReport is the --json output of brench doctor. The field set is
// stable: new checks may be added, existing names keep their meaning.
//
//	schema   "brench.doctor/v1"
//	os, arch the platform brench runs on (GOOS/GOARCH)
//	checks   in a fixed order: build, cpus, open-files, ephemeral-ports,
//	         time-wait, clock, power, and target when a URL was given
//	summary  number of checks per status
//	verdict  one plain-English line
type DoctorReport struct {
	Schema  string         `json:"schema"`
	OS      string         `json:"os"`
	Arch    string         `json:"arch"`
	Checks  []DoctorCheck  `json:"checks"`
	Summary map[string]int `json:"summary"`
	Verdict string         `json:"verdict"`
}

// doctorEnv is everything the checks read from the host, so tests can feed
// in another machine.
type doctorEnv struct {
	goos       string
	numCPU     int
	gomaxprocs int
	goVersion  string
	brench     string // buildinfo line: version, commit, date, Go, platform
	build      *debug.BuildInfo
	readFile   func(path string) ([]byte, error)
	run        func(name string, args ...string) (string, error)
	lookupIP   func(host string) ([]net.IP, error)
	fdLimit    func() (soft, hard uint64, err error)              // errFDNotApplicable on Windows
	clockStep  func() time.Duration                               // smallest observed time.Now step
	clock      clock.Info                                         // the measurement clock brench uses (internal/clock)
	getenv     func(string) string                                // proxy and container variables (nil = unknown)
	probe      func(rawURL string, allowPrivate bool) probeResult // one connection to the target (nil = not probed)
}

var errFDNotApplicable = errors.New("not applicable on this OS")

func hostDoctorEnv() doctorEnv {
	bi, _ := debug.ReadBuildInfo()
	return doctorEnv{
		goos:       runtime.GOOS,
		numCPU:     runtime.NumCPU(),
		gomaxprocs: runtime.GOMAXPROCS(0),
		goVersion:  runtime.Version(),
		brench:     buildinfo.Current().Line(),
		build:      bi,
		readFile:   os.ReadFile,
		run:        runWithTimeout,
		lookupIP: func(host string) ([]net.IP, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			ips := make([]net.IP, len(addrs))
			for i, a := range addrs {
				ips[i] = a.IP
			}
			return ips, err
		},
		fdLimit:   fdLimit,
		clockStep: measureClockStep,
		clock:     clock.Describe(),
		getenv:    os.Getenv,
		probe:     probeTarget,
	}
}

// runWithTimeout runs a read-only system tool, giving up after 3 seconds.
func runWithTimeout(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

// measureClockStep returns the smallest non-zero difference between two
// consecutive time.Now readings: 50 samples or about 200 ms, whichever
// comes first (a coarse clock steps every 0.5-16 ms).
func measureClockStep() time.Duration {
	best := time.Duration(1<<63 - 1)
	begin := time.Now()
	for i := 0; i < 50 && time.Since(begin) < 200*time.Millisecond; i++ {
		t0 := time.Now()
		t1 := time.Now()
		for t1.Sub(t0) == 0 {
			t1 = time.Now()
		}
		if d := t1.Sub(t0); d > 0 && d < best {
			best = d
		}
	}
	return best
}

func (a *App) doctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	asJSON := fs.Bool("json", false, "")
	fs.Bool("no-color", false, "") // accepted like every command; doctor prints no colour
	allowPrivate := fs.Bool("allow-private", false, "")
	offline := fs.Bool("offline", false, "")
	// Accept the URL before or after the flags.
	var target string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		target, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.showHelp(doctorHelp)
			return ExitOK
		}
		fmt.Fprintf(a.stderr, "brench doctor: %v\nRun 'brench help doctor' for usage.\n", flagx.Explain(err, fs))
		return ExitUsage
	}
	if fs.NArg() > 0 {
		if target != "" || fs.NArg() > 1 {
			fmt.Fprintf(a.stderr, "brench doctor: takes at most one URL, got %q too\nUsage: brench doctor [URL] [--json]\n", fs.Arg(fs.NArg()-1))
			return ExitUsage
		}
		target = fs.Arg(0)
	}
	if target != "" {
		if _, err := targetHost(target); err != nil {
			fmt.Fprintf(a.stderr, "brench doctor: %v\n", err)
			return ExitUsage
		}
	}
	rep := runDoctorOpts(a.doctorEnv(), target, doctorOpts{allowPrivate: *allowPrivate, offline: *offline})
	code := ExitOK
	if rep.Summary[docFail] > 0 {
		code = ExitAssertions
	}
	if *asJSON {
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(a.stderr, "brench doctor: %v\n", err)
			return ExitRunFailed
		}
		return code
	}
	writeDoctor(a.stdout, rep, a.lineWidth(a.stdout), target)
	return code
}

// targetHost validates a doctor URL and returns its host.
func targetHost(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", fmt.Errorf("%q is not an http(s) URL; include the scheme, e.g. brench doctor https://api.example.com/", raw)
	}
	return u.Hostname(), nil
}

// doctorOpts are the flags that change what doctor may do to the target.
type doctorOpts struct {
	allowPrivate, offline bool
}

func runDoctor(env doctorEnv, target string) DoctorReport {
	return runDoctorOpts(env, target, doctorOpts{})
}

func runDoctorOpts(env doctorEnv, target string, o doctorOpts) DoctorReport {
	checks := []DoctorCheck{
		checkBuild(env),
		checkCPUs(env.numCPU, env.gomaxprocs),
		checkOpenFiles(env),
	}
	ports := checkPorts(env)
	checks = append(checks, ports.check, checkTimeWait(env.goos, ports.count))
	if env.goos == "windows" {
		checks = append(checks, checkAcceptQueue())
	}
	checks = append(checks, checkClock(env), checkPower(env))
	si := readSysInfo(env)
	checks = append(checks, checkBattery(si), checkVirtualization(env, si), checkProxy(env))
	if target != "" {
		t := checkTarget(env, target)
		checks = append(checks, t)
		if t.Status != docFail {
			checks = append(checks, checkReachable(env, target, targetIsPrivate(env, target), o.allowPrivate, o.offline))
		}
	}
	rep := DoctorReport{Schema: "brench.doctor/v1", OS: env.goos, Arch: runtime.GOARCH, Checks: checks,
		Summary: map[string]int{docOK: 0, docWarn: 0, docInfo: 0, docUnknown: 0, docFail: 0}}
	var warned, failed []string
	for _, c := range checks {
		rep.Summary[c.Status]++
		switch c.Status {
		case docWarn:
			warned = append(warned, c.Name)
		case docFail:
			failed = append(failed, c.Name)
		}
	}
	switch {
	case len(failed) > 0:
		rep.Verdict = fmt.Sprintf("%d %s failed (%s): a benchmark would fail or measure the wrong thing. Fix %s first.", len(failed), plural(len(failed), "check", "checks"), strings.Join(failed, ", "), plural(len(failed), "it", "them"))
	case len(warned) == 0:
		rep.Verdict = "Nothing here should distort a benchmark. Still run it more than once, and use brench vs for A/B comparisons."
	default:
		rep.Verdict = fmt.Sprintf("%d %s (%s): fix %s, or say so next to any number you publish.", len(warned), plural(len(warned), "warning", "warnings"), strings.Join(warned, ", "), plural(len(warned), "it", "them"))
	}
	return rep
}

// writeDoctor prints the checks as a table. On a terminal of known width
// (width > 0) findings and advice wrap on words under their own column, so
// a long finding does not break mid-word at the edge; 0 writes each on one
// line (files, pipes).
func writeDoctor(w io.Writer, rep DoctorReport, width int, target string) {
	name := 0
	for _, c := range rep.Checks {
		name = max(name, len(c.Name))
	}
	col := 2 + 7 + 2 + name + 2
	text := func(lead, s string, hang int) {
		if width <= 0 || width-col-hang < 24 {
			fmt.Fprintf(w, "%s%s\n", lead, s)
			return
		}
		for i, l := range wrapText(s, width-col-hang) {
			if i == 0 {
				fmt.Fprintf(w, "%s%s\n", lead, l)
				continue
			}
			pad := min(col+hang, max(width-tui.VisibleWidth(l), 0)) // a long URL moves left, never split
			fmt.Fprintf(w, "%s%s\n", strings.Repeat(" ", pad), l)
		}
	}
	fmt.Fprintf(w, "brench doctor (%s/%s)\n\n", rep.OS, rep.Arch)
	for _, c := range rep.Checks {
		text(fmt.Sprintf("  %-7s  %-*s  ", strings.ToUpper(c.Status), name, c.Name), c.Finding, 0)
		if c.Advice != "" {
			text(strings.Repeat(" ", col)+"-> ", c.Advice, 3)
		}
	}
	fmt.Fprintln(w)
	for _, s := range append([]string{rep.Verdict}, strings.Split(doctorNext(rep, target), "\n")...) {
		if width <= 0 || strings.HasPrefix(s, "  brench ") { // a command stays whole
			fmt.Fprintln(w, s)
			continue
		}
		for i, l := range wrapText(s, width-2) {
			if i > 0 {
				l = "  " + l
			}
			fmt.Fprintln(w, l)
		}
	}
}

// doctorNext is the next command for a beginner after doctor: check a
// target too, contact it, or benchmark it.
func doctorNext(rep DoctorReport, target string) string {
	if target == "" {
		return "Next: brench doctor URL checks a target too; brench quickstart runs a first benchmark and explains it."
	}
	private := ""
	for _, c := range rep.Checks {
		if c.Name == "reachable" && strings.Contains(c.Finding, "not contacted") && strings.Contains(c.Advice, "--allow-private") {
			return "Next, if the server is yours, contact it once:\n  brench doctor " + shellQuote(target) + " --allow-private"
		}
		if strings.Contains(c.Advice, "--allow-private") {
			private = " --allow-private"
		}
		if c.Status == docFail {
			return "Next: fix the failed checks above, then run brench doctor again."
		}
	}
	return "Next, a first benchmark (10 connections for 10 s):\n  brench " + shellQuote(target) + private
}

func checkBuild(env doctorEnv) DoctorCheck {
	c := DoctorCheck{Name: "build", Status: docOK, Finding: "built with " + env.goVersion}
	if env.brench != "" {
		// The same identity `brench version` and /health report, so a shared
		// doctor output says exactly which binary was checked.
		c.Finding = env.brench
	}
	if env.build == nil {
		return c
	}
	for _, s := range env.build.Settings {
		switch {
		case s.Key == "-race" && s.Value == "true":
			c.Status, c.Finding = docWarn, "built with -race: the race detector makes every request several times slower"
			c.Advice = "rebuild without -race (go build .) before measuring"
			return c
		case s.Key == "-gcflags" && strings.Contains(s.Value, "-N"):
			c.Status, c.Finding = docWarn, "built with optimisations off (-gcflags "+s.Value+")"
			c.Advice = "rebuild without -gcflags -N/-l before measuring"
			return c
		}
	}
	return c
}

func checkCPUs(numCPU, gomaxprocs int) DoctorCheck {
	c := DoctorCheck{Name: "cpus", Status: docOK, Finding: fmt.Sprintf("%d logical CPUs, GOMAXPROCS %d", numCPU, gomaxprocs)}
	switch {
	case gomaxprocs < numCPU:
		c.Status = docWarn
		c.Advice = "GOMAXPROCS is below the CPU count (a container quota or the GOMAXPROCS env var): brench may become the bottleneck; raise the quota or unset GOMAXPROCS"
	case numCPU <= 2:
		c.Status = docWarn
		c.Advice = "with 2 or fewer CPUs the load generator itself can limit throughput; watch brench's CPU use or use a bigger machine / brench run --agents"
	}
	return c
}

func checkOpenFiles(env doctorEnv) DoctorCheck {
	c := DoctorCheck{Name: "open-files"}
	soft, hard, err := env.fdLimit()
	switch {
	case errors.Is(err, errFDNotApplicable):
		c.Status, c.Finding = docInfo, "not applicable on "+env.goos+" (no per-process descriptor limit like ulimit -n)"
	case err != nil:
		c.Status, c.Finding = docUnknown, "could not read the open-file limit: "+err.Error()
	case soft < 10000:
		c.Status = docWarn
		c.Finding = fmt.Sprintf("open-file limit %d (hard %s): each connection needs one", soft, fmtLimit(hard))
		c.Advice = fmt.Sprintf("raise it in this shell before high-concurrency runs: ulimit -n %d", min(hard, 65536))
	default:
		c.Status, c.Finding = docOK, fmt.Sprintf("open-file limit %d (hard %s)", soft, fmtLimit(hard))
	}
	return c
}

func fmtLimit(n uint64) string {
	if n >= 1<<62 {
		return "unlimited"
	}
	return strconv.FormatUint(n, 10)
}

type portResult struct {
	check DoctorCheck
	count int // 0 when unknown
}

var (
	netshStart = regexp.MustCompile(`(?i)start port\s*:\s*(\d+)`)
	netshCount = regexp.MustCompile(`(?i)number of ports\s*:\s*(\d+)`)
)

// parsePortRange reads the ephemeral range from the platform's own output and
// returns first port and count.
func parsePortRange(goos, out string) (first, count int, ok bool) {
	switch goos {
	case "windows":
		s, n := netshStart.FindStringSubmatch(out), netshCount.FindStringSubmatch(out)
		if s == nil || n == nil {
			return 0, 0, false
		}
		first, _ = strconv.Atoi(s[1])
		count, _ = strconv.Atoi(n[1])
		return first, count, count > 0
	default: // linux: "32768\t60999"; darwin: sysctl -n prints "49152\n65535"
		f := strings.Fields(out)
		if len(f) != 2 {
			return 0, 0, false
		}
		lo, err1 := strconv.Atoi(f[0])
		hi, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || hi < lo {
			return 0, 0, false
		}
		return lo, hi - lo + 1, true
	}
}

func checkPorts(env doctorEnv) portResult {
	c := DoctorCheck{Name: "ephemeral-ports"}
	var out string
	var err error
	switch env.goos {
	case "linux":
		var b []byte
		b, err = env.readFile("/proc/sys/net/ipv4/ip_local_port_range")
		out = string(b)
	case "darwin", "freebsd":
		out, err = env.run("sysctl", "-n", "net.inet.ip.portrange.first", "net.inet.ip.portrange.last")
	case "windows":
		out, err = env.run("netsh", "int", "ipv4", "show", "dynamicport", "tcp")
	default:
		err = errors.New("no known way to read it on " + env.goos)
	}
	first, count, ok := 0, 0, false
	if err == nil {
		first, count, ok = parsePortRange(env.goos, out)
	}
	if !ok {
		c.Status, c.Finding = docUnknown, "could not read the ephemeral port range"
		return portResult{check: c}
	}
	c.Finding = fmt.Sprintf("%d ephemeral ports (%d-%d) for outgoing connections", count, first, first+count-1)
	if count < 16384 {
		c.Status = docWarn
		c.Advice = "a small range runs out under connection churn; widen it (Linux: sysctl net.ipv4.ip_local_port_range=\"1024 65535\")"
	} else {
		c.Status = docOK
	}
	return portResult{check: c, count: count}
}

// timeWaitSeconds is how long a closed connection's port stays unusable by
// default: Linux 60 s, Windows 120 s (TcpTimedWaitDelay), macOS 2*MSL = 30 s.
func timeWaitSeconds(goos string) int {
	switch goos {
	case "windows":
		return 120
	case "darwin", "freebsd":
		return 30
	default:
		return 60
	}
}

// checkAcceptQueue explains the Windows listen backlog: a local target
// refuses connections beyond it while it is slow to accept (measured: 200
// for a Go listener; 300 simultaneous dials give 100 "connection refused").
func checkAcceptQueue() DoctorCheck {
	return DoctorCheck{Name: "accept-queue", Status: docInfo,
		Finding: fmt.Sprintf("a server on Windows queues about 200 connections it has not accepted yet and refuses the rest (Linux and macOS drop and retry instead); on Windows brench opens at most %d new connections at once, then %d per second, unless --max-dials-per-sec says otherwise", loadtest.DefaultDialBurst, loadtest.DefaultDialRate),
		Advice:  "\"connection refused\" from a local target at the start of a run or right after a stall is this queue overflowing: add --warmup, lower --max-dials-per-sec, or run the target on another machine"}
}

func checkTimeWait(goos string, ports int) DoctorCheck {
	c := DoctorCheck{Name: "time-wait", Status: docInfo}
	tw := timeWaitSeconds(goos)
	if ports == 0 {
		c.Finding = fmt.Sprintf("closed connections hold their port for about %d s (TIME_WAIT)", tw)
	} else {
		c.Finding = fmt.Sprintf("brench reuses keep-alive connections; if the target closes them, at most about %d new connections/s are sustainable (%d ports / %d s TIME_WAIT)", ports/tw, ports, tw)
	}
	c.Advice = "if a run shows connect errors that grow over time, check that the target keeps connections alive (no Connection: close)"
	return c
}

func checkClock(env doctorEnv) DoctorCheck {
	c := DoctorCheck{Name: "clock"}
	if env.goos == "windows" {
		return checkWindowsClock(env.clock)
	}
	if env.goos == "linux" {
		if b, err := env.readFile("/sys/devices/system/clocksource/clocksource0/current_clocksource"); err == nil {
			src := strings.TrimSpace(string(b))
			if src == "tsc" {
				c.Status, c.Finding = docOK, "clock source tsc (fast, no system call per reading)"
				return c
			}
			c.Status, c.Finding = docWarn, "clock source "+src+": each timestamp may cost a system call or more, adding to every latency"
			c.Advice = "on bare metal or a VM that exposes a stable TSC, switch to tsc (clocksource=tsc on the kernel command line); otherwise treat sub-10 µs differences as noise"
			return c
		}
	}
	step := env.clockStep()
	switch {
	case step <= 0 || step == time.Duration(1<<63-1):
		c.Status, c.Finding = docUnknown, "could not measure the clock resolution"
	case step <= time.Microsecond:
		c.Status, c.Finding = docOK, "runtime monotonic (nanosecond resolution)"
	case step <= 100*time.Microsecond:
		c.Status, c.Finding = docInfo, fmt.Sprintf("time.Now resolution about %s", step)
		c.Advice = "latencies are quantised to this step; differences smaller than it are not measurable"
	default:
		c.Status, c.Finding = docWarn, fmt.Sprintf("time.Now resolution about %s: every latency is rounded to this step, so sub-millisecond numbers are not trustworthy", step)
		c.Advice = "run on a machine or VM with a high-resolution clock, and do not trust latencies below a few times this step"
	}
	return c
}

// checkWindowsClock reports the measurement clock internal/clock chose at
// start-up. On Windows Go's runtime clock steps 0.3-1 ms, so brench times
// latency with QueryPerformanceCounter unless told otherwise (docs/timing.md).
func checkWindowsClock(in clock.Info) DoctorCheck {
	c := DoctorCheck{Name: "clock"}
	step := in.RuntimeStep.Round(100 * time.Nanosecond)
	switch {
	case in.Source == "qpc":
		c.Status = docOK
		c.Finding = fmt.Sprintf("QueryPerformanceCounter (0.1 µs steps); Go's runtime clock steps %s here, so brench does not use it for latency. Timer wake-ups on Windows run ~0.3-0.6 ms late: expect fixed-rate runs to show a little generator lateness.", fmtMs(float64(step)/1e6))
	case strings.Contains(in.Reason, "BRENCH_CLOCK=runtime"):
		c.Status = docWarn
		c.Finding = fmt.Sprintf("clock forced to the runtime clock, which steps %s: latencies below that are quantized (p50 can read 0 ms).", fmtMs(float64(step)/1e6))
		c.Advice = "Unset BRENCH_CLOCK."
	case strings.HasPrefix(in.Reason, "QueryPerformanceCounter unavailable"):
		c.Status, c.Finding = docWarn, in.Reason
		c.Advice = "latencies below the runtime clock step are not measurable here; see docs/timing.md"
	case in.Source == "runtime" && in.Reason != "":
		c.Status, c.Finding = docOK, "runtime monotonic clock: "+in.Reason
	default:
		c.Status, c.Finding = docUnknown, "could not tell which clock brench uses"
	}
	return c
}

var powerScheme = regexp.MustCompile(`\(([^)]+)\)\s*$`)

func checkPower(env doctorEnv) DoctorCheck {
	c := DoctorCheck{Name: "power"}
	switch env.goos {
	case "linux":
		b, err := env.readFile("/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor")
		if err != nil {
			c.Status, c.Finding = docUnknown, "no cpufreq governor visible (common in VMs and containers)"
			return c
		}
		gov := strings.TrimSpace(string(b))
		if gov == "performance" {
			c.Status, c.Finding = docOK, "CPU governor performance"
		} else {
			c.Status, c.Finding = docWarn, "CPU governor "+gov+": clock speed changes with load, which moves latency between runs"
			c.Advice = "for stable numbers: sudo cpupower frequency-set -g performance (restore afterwards)"
		}
		if t, err := env.readFile("/sys/devices/system/cpu/intel_pstate/no_turbo"); err == nil && strings.TrimSpace(string(t)) == "0" {
			c.Finding += "; turbo boost on (speed varies with temperature)"
		}
	case "windows":
		out, err := env.run("powercfg", "/getactivescheme")
		m := powerScheme.FindStringSubmatch(strings.TrimSpace(out))
		if err != nil || m == nil {
			c.Status, c.Finding = docUnknown, "could not read the active power plan"
			return c
		}
		name := m[1]
		if l := strings.ToLower(name); strings.Contains(l, "high performance") || strings.Contains(l, "ultimate") {
			c.Status, c.Finding = docOK, "power plan "+name
		} else {
			c.Status, c.Finding = docWarn, "power plan "+name+": the CPU may slow down or park cores between bursts"
			c.Advice = "plug in and switch to High performance (powercfg /setactive SCHEME_MIN) while benchmarking"
		}
	case "darwin":
		out, err := env.run("pmset", "-g")
		switch {
		case err != nil:
			c.Status, c.Finding = docUnknown, "could not read pmset"
		case regexp.MustCompile(`(?m)^\s*lowpowermode\s+1`).MatchString(out):
			c.Status, c.Finding = docWarn, "Low Power Mode is on: the CPU is throttled"
			c.Advice = "turn it off in System Settings > Battery and plug in"
		default:
			c.Status, c.Finding = docInfo, "Low Power Mode is off"
			c.Advice = "run on mains power; laptops throttle on battery and when hot"
		}
	default:
		c.Status, c.Finding = docUnknown, "no power hints for "+env.goos
	}
	return c
}

// pinApart is the doctor's advice to keep brench and a server on this
// machine on separate CPUs, in the words of the OS it runs on.
func pinApart(goos string) string {
	switch goos {
	case "linux":
		return ", or pin them apart (taskset -c 0-3 server; taskset -c 4-7 brench ...)"
	case "windows":
		return ", or pin them apart (cmd: start /affinity 0F server.exe, then start /affinity F0 brench ...)"
	}
	return "" // macOS has no way to pin a process to CPUs
}

func checkTarget(env doctorEnv, raw string) DoctorCheck {
	c := DoctorCheck{Name: "target"}
	host, err := targetHost(raw)
	if err != nil {
		c.Status, c.Finding = docWarn, err.Error()
		return c
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else if ips, err = env.lookupIP(host); err != nil || len(ips) == 0 {
		c.Status, c.Finding = docFail, "could not resolve "+host
		c.Advice = "check the host name and your DNS; brench run will fail the same way"
		return c
	}
	loop, private := false, false
	for _, ip := range ips {
		switch {
		case ip.IsLoopback() || ip.IsUnspecified():
			loop = true
		case loadtest.IsPrivateIP(ip):
			private = true
		}
	}
	switch {
	case loop:
		c.Status, c.Finding = docWarn, "the target is on this machine (loopback): brench and the server compete for the same CPUs"
		c.Advice = "run the server on another machine" + pinApart(env.goos) + "; needs --allow-private"
	case private:
		c.Status, c.Finding = docInfo, "the target is on a private network"
		c.Advice = "brench blocks private addresses unless you pass --allow-private; make sure you own or may test it"
	default:
		c.Status, c.Finding = docOK, "the target is a public address on another machine"
		c.Advice = "internet paths add variable latency; benchmark from a machine close to the target for server-side numbers"
	}
	return c
}
