package cli

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/loadtest"
)

// docFail is a blocking problem: brench run would fail or measure nothing
// useful. brench doctor exits 1 when any check fails.
const docFail = "fail"

// probeResult is what one connection to the target found.
type probeResult struct {
	connectErr error         // DNS or TCP error ("" = connected)
	connect    time.Duration // TCP connect
	tlsErr     error         // https only
	tlsVersion string        // "TLS 1.3"
	alpn       string        // "h2", "http/1.1" or ""
	certDays   int           // days until the leaf certificate expires (https)
	httpErr    error         // the single GET
	status     int
	ttfb       time.Duration // GET to first byte
}

// errDoctorPrivate: the probe's dialer refused a private address.
var errDoctorPrivate = errors.New("the name resolved to a private or loopback address")

// probeTarget connects to raw once: TCP, TLS for https, and one GET. It
// never uses a proxy, the same as brench run, and unless allowPrivate it
// refuses private addresses at dial time, as brench run's dialer does (the
// name may resolve differently than when doctor looked it up).
func probeTarget(raw string, allowPrivate bool) probeResult {
	var pr probeResult
	u, err := url.Parse(raw)
	if err != nil {
		pr.connectErr = err
		return pr
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	addr := net.JoinHostPort(u.Hostname(), port)
	d := net.Dialer{Timeout: 5 * time.Second}
	if !allowPrivate {
		d.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip != nil && loadtest.IsPrivateIP(ip) {
				return errDoctorPrivate
			}
			return nil
		}
	}
	// clock: on Windows time.Now steps 0.5-2 ms, so a loopback connect
	// read "0 ms"; internal/clock uses QueryPerformanceCounter there
	t0 := clock.Now()
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		pr.connectErr = err
		return pr
	}
	pr.connect = clock.Since(t0)
	if u.Scheme == "https" {
		tc := tls.Client(conn, &tls.Config{ServerName: u.Hostname(), NextProtos: []string{"h2", "http/1.1"}})
		_ = tc.SetDeadline(time.Now().Add(5 * time.Second))
		if err := tc.Handshake(); err != nil {
			conn.Close()
			pr.tlsErr = err
			return pr
		}
		st := tc.ConnectionState()
		pr.tlsVersion = tls.VersionName(st.Version)
		pr.alpn = st.NegotiatedProtocol
		if len(st.PeerCertificates) > 0 {
			pr.certDays = int(time.Until(st.PeerCertificates[0].NotAfter).Hours() / 24)
		}
	}
	conn.Close()

	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 5 * time.Second},
		// Report the first answer, like brench run does by default.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, raw, nil)
	if err != nil {
		pr.httpErr = err
		return pr
	}
	req.Header.Set("User-Agent", "brench-doctor")
	t1 := clock.Now()
	resp, err := client.Do(req)
	if err != nil {
		pr.httpErr = err
		return pr
	}
	pr.ttfb = clock.Since(t1)
	pr.status = resp.StatusCode
	_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)
	resp.Body.Close()
	return pr
}

func shortMs(d time.Duration) string {
	if d < time.Microsecond {
		return "under 0.001 ms" // below the clock's step, not zero
	}
	return fmtMs(float64(d) / float64(time.Millisecond))
}

// checkReachable turns a probe into a check. private says whether the
// target is loopback or private; such targets are contacted only with
// --allow-private, like every other brench command.
func checkReachable(env doctorEnv, raw string, private, allowPrivate, offline bool) DoctorCheck {
	c := DoctorCheck{Name: "reachable"}
	switch {
	case offline:
		c.Status, c.Finding = docInfo, "not contacted (--offline)"
		return c
	case private && !allowPrivate:
		c.Status, c.Finding = docInfo, "not contacted: the target is a private or loopback address"
		c.Advice = "add --allow-private to let doctor connect once and send one GET (only for servers you own)"
		return c
	case env.probe == nil:
		c.Status, c.Finding = docUnknown, "could not probe the target here"
		return c
	}
	pr := env.probe(raw, allowPrivate)
	switch {
	case errors.Is(pr.connectErr, errDoctorPrivate) || errors.Is(pr.httpErr, errDoctorPrivate):
		c.Status, c.Finding = docInfo, "not contacted: the target is a private or loopback address"
		c.Advice = "add --allow-private to let doctor connect once and send one GET (only for servers you own)"
		return c
	case pr.connectErr != nil:
		c.Status, c.Finding = docFail, "cannot connect: "+plainNetError(pr.connectErr)
		c.Advice = "check that the server is running and the host and port are right; a firewall or VPN may be in the way. brench uses a proxy only with --proxy URL (or --proxy env)"
		return c
	case pr.tlsErr != nil:
		c.Status, c.Finding = docFail, "TLS handshake failed: "+pr.tlsErr.Error()
		c.Advice = "the certificate is not trusted for this name (self-signed, expired or wrong host); brench run checks certificates too: trust your CA with brench run --cacert ca.pem, or fix the certificate (-k skips the check, but the numbers are then not comparable)"
		return c
	}
	parts := []string{"connected in " + shortMs(pr.connect)}
	if pr.tlsVersion != "" {
		p := pr.tlsVersion
		if pr.alpn != "" {
			p += " (" + pr.alpn + ")"
		}
		parts = append(parts, p)
	}
	if pr.httpErr != nil {
		c.Status = docFail
		c.Finding = strings.Join(parts, ", ") + "; the GET failed: " + plainNetError(pr.httpErr)
		c.Advice = "the port is open but did not answer HTTP; is it the right port and scheme (http vs https)?"
		return c
	}
	parts = append(parts, fmt.Sprintf("GET answered %d in %s", pr.status, shortMs(pr.ttfb)))
	c.Finding = strings.Join(parts, ", ")
	c.Status = docOK
	switch {
	case pr.status == 401 || pr.status == 403:
		c.Status = docWarn
		c.Advice = "the server wants credentials: add -H \"Authorization: Bearer $TOKEN\" (or a ${env:TOKEN} header in the config), or every request counts as a failure"
	case pr.status == 404:
		c.Status = docWarn
		c.Advice = "404: is the path right? A benchmark of a 404 page measures the wrong thing"
	case pr.status == 405:
		c.Status = docWarn
		c.Advice = "405: this URL does not take GET; set -m POST (and -b BODY) on brench run"
	case pr.status == 429:
		c.Status = docWarn
		c.Advice = "429: the server is rate-limiting you already; a benchmark will mostly measure the limiter"
	case pr.status >= 500:
		c.Status = docWarn
		c.Advice = "the server answered with an error before any load; fix that first"
	case pr.status >= 300 && pr.status < 400:
		c.Status = docInfo
		c.Advice = "a redirect: brench measures the redirect itself, not the page it points to; benchmark the final URL"
	}
	if pr.certDays > 0 && pr.certDays < 14 && c.Status == docOK {
		c.Status = docWarn
		c.Advice = fmt.Sprintf("the certificate expires in %d days", pr.certDays)
	}
	return c
}

// plainNetError rewords the common network errors.
func plainNetError(err error) string {
	var dnsErr *net.DNSError
	s := err.Error()
	switch {
	case errors.As(err, &dnsErr):
		return "the host name does not resolve (" + dnsErr.Name + ")"
	case strings.Contains(s, "refused") || strings.Contains(s, "actively refused"):
		return "connection refused (nothing is listening on that port)"
	case strings.Contains(s, "timeout") || strings.Contains(s, "timed out"):
		return "timed out (a firewall, a wrong address, or the server is overloaded)"
	}
	// Never print resolved addresses: local IPs are personal data.
	return addrPattern.ReplaceAllString(s, "<address>")
}

var addrPattern = regexp.MustCompile(`\[[0-9A-Fa-f:.%a-z]+\](:\d+)?|\b\d{1,3}(\.\d{1,3}){3}(:\d+)?\b`)

// proxyVars are the variables other tools read to route through a proxy.
var proxyVars = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"}

func checkProxy(env doctorEnv) DoctorCheck {
	c := DoctorCheck{Name: "proxy"}
	if env.getenv == nil {
		c.Status, c.Finding = docUnknown, "environment not readable"
		return c
	}
	var set []string
	for _, v := range proxyVars {
		if env.getenv(v) != "" {
			set = append(set, v)
		}
	}
	if len(set) == 0 {
		c.Status, c.Finding = docOK, "no proxy variables set: requests go straight to the target"
		return c
	}
	// Names only: proxy URLs often carry credentials.
	c.Status = docInfo
	c.Finding = strings.Join(set, ", ") + " set, but brench sends load direct unless you pass --proxy (through a proxy it measures the proxy too)"
	c.Advice = "requests go direct; if this network reaches the target only through the proxy, run from a machine with a direct route, or use brench run --proxy env and read the numbers as proxy plus target"
	return c
}

var vmPattern = regexp.MustCompile(`(?i)(vmware|virtualbox|kvm|qemu|xen|hvm domu|virtual machine|parallels|amazon ec2|google compute engine|bochs|bhyve)`)

// sysInfo is what one query of the OS says about the machine itself.
type sysInfo struct {
	vendor, model string // Windows Win32_ComputerSystem / Linux DMI
	battery       string // "discharging", "ac", "none" or "" (unknown)
}

const winSysScript = `$c=Get-CimInstance Win32_ComputerSystem; $b=@(Get-CimInstance Win32_Battery); "vendor=$($c.Manufacturer)"; "model=$($c.Model)"; "battery=$(($b | ForEach-Object { $_.BatteryStatus }) -join ',')"`

func readSysInfo(env doctorEnv) sysInfo {
	var si sysInfo
	switch env.goos {
	case "windows":
		out, err := env.run("powershell", "-NoProfile", "-NonInteractive", "-Command", winSysScript)
		if err != nil {
			return si
		}
		for _, line := range strings.Split(out, "\n") {
			k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
			switch k {
			case "vendor":
				si.vendor = v
			case "model":
				si.model = v
			case "battery":
				si.battery = "none"
				for _, s := range strings.Split(v, ",") {
					// Win32_Battery.BatteryStatus: 1 = discharging, 2 = on AC.
					switch strings.TrimSpace(s) {
					case "1":
						si.battery = "discharging"
					case "":
					default:
						if si.battery == "none" {
							si.battery = "ac"
						}
					}
				}
			}
		}
	case "linux":
		if b, err := env.readFile("/sys/class/dmi/id/sys_vendor"); err == nil {
			si.vendor = strings.TrimSpace(string(b))
		}
		if b, err := env.readFile("/sys/class/dmi/id/product_name"); err == nil {
			si.model = strings.TrimSpace(string(b))
		}
		si.battery = "none"
		for _, bat := range []string{"BAT0", "BAT1", "battery"} {
			b, err := env.readFile("/sys/class/power_supply/" + bat + "/status")
			if err != nil {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(string(b)), "discharging") {
				si.battery = "discharging"
			} else if si.battery == "none" {
				si.battery = "ac"
			}
		}
	case "darwin":
		if out, err := env.run("sysctl", "-n", "kern.hv_vmm_present"); err == nil && strings.TrimSpace(out) == "1" {
			si.model = "virtual machine"
		}
		if out, err := env.run("pmset", "-g", "batt"); err == nil {
			switch {
			case strings.Contains(out, "'Battery Power'"):
				si.battery = "discharging"
			case strings.Contains(out, "InternalBattery"):
				si.battery = "ac"
			default:
				si.battery = "none"
			}
		}
	}
	return si
}

// checkVirtualization reports containers, CPU quotas and VMs.
func checkVirtualization(env doctorEnv, si sysInfo) DoctorCheck {
	c := DoctorCheck{Name: "machine"}
	var where []string
	container := false
	if env.goos == "linux" {
		for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
			if _, err := env.readFile(p); err == nil {
				container = true
			}
		}
		if b, err := env.readFile("/proc/1/cgroup"); err == nil && regexp.MustCompile(`docker|kubepods|containerd|lxc|libpod`).Match(b) {
			container = true
		}
		if env.getenv != nil && env.getenv("KUBERNETES_SERVICE_HOST") != "" {
			container = true
		}
	}
	if container {
		where = append(where, "a container")
	}
	vm := vmPattern.MatchString(si.vendor + " " + si.model)
	if env.goos == "linux" && !vm {
		if b, err := env.readFile("/proc/cpuinfo"); err == nil && regexp.MustCompile(`(?m)^flags\s*:.*\bhypervisor\b`).Match(b) {
			vm = true
		}
	}
	if vm {
		name := strings.TrimSpace(si.model)
		if name == "" || !vmPattern.MatchString(name) {
			name = strings.TrimSpace(si.vendor)
		}
		if name == "" {
			name = "hypervisor"
		}
		where = append(where, "a virtual machine ("+name+")")
	}
	// A cgroup v2 CPU quota below the CPU count throttles brench in bursts.
	if env.goos == "linux" {
		if b, err := env.readFile("/sys/fs/cgroup/cpu.max"); err == nil {
			f := strings.Fields(string(b))
			if len(f) == 2 && f[0] != "max" {
				q, err1 := strconv.ParseFloat(f[0], 64)
				p, err2 := strconv.ParseFloat(f[1], 64)
				if err1 == nil && err2 == nil && p > 0 && q/p < float64(env.numCPU) {
					c.Status = docWarn
					c.Finding = fmt.Sprintf("running in %s with a CPU quota of %.1f CPUs (of %d)", orWord(where, "a cgroup"), q/p, env.numCPU)
					c.Advice = "the quota throttles brench in bursts, which shows up as latency; raise the container's CPU limit or set GOMAXPROCS to the quota"
					return c
				}
			}
		}
	}
	if len(where) == 0 {
		if si.vendor == "" && si.model == "" && env.goos != "linux" {
			c.Status, c.Finding = docUnknown, "could not tell whether this is a VM or a container"
			return c
		}
		c.Status, c.Finding = docOK, "no container or virtual machine detected"
		return c
	}
	c.Status = docInfo
	c.Finding = "running in " + strings.Join(where, " and ")
	c.Advice = "other tenants and CPU steal move numbers between runs: compare results from the same machine only, and repeat runs"
	return c
}

func orWord(xs []string, def string) string {
	if len(xs) == 0 {
		return def
	}
	return strings.Join(xs, " and ")
}

func checkBattery(si sysInfo) DoctorCheck {
	c := DoctorCheck{Name: "battery"}
	switch si.battery {
	case "discharging":
		c.Status, c.Finding = docWarn, "running on battery: laptops slow the CPU down to save power"
		c.Advice = "plug in before benchmarking"
	case "ac":
		c.Status, c.Finding = docOK, "on mains power"
	case "none":
		c.Status, c.Finding = docOK, "no battery (desktop, server or VM)"
	default:
		c.Status, c.Finding = docUnknown, "could not read the power source"
	}
	return c
}

// targetIsPrivate says whether raw resolves to a loopback, private or
// link-local address (any of them).
func targetIsPrivate(env doctorEnv, raw string) bool {
	host, err := targetHost(raw)
	if err != nil {
		return false
	}
	ips := []net.IP{net.ParseIP(host)}
	if ips[0] == nil {
		if l := strings.ToLower(host); l == "localhost" || strings.HasSuffix(l, ".localhost") {
			return true
		}
		if ips, err = env.lookupIP(host); err != nil {
			return false
		}
	}
	for _, ip := range ips {
		if loadtest.IsPrivateIP(ip) {
			return true
		}
	}
	return false
}

// doctorEnv is the host environment; tests replace doctorEnvFor.
func (a *App) doctorEnv() doctorEnv { return doctorEnvFor() }

var doctorEnvFor = hostDoctorEnv
