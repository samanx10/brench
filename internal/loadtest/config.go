package loadtest

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// PrivateHint is how a user allows private targets, appended to every
// "private target blocked" error so each surface (CLI, web UI, MCP) says what
// to do next.
const PrivateHint = "brench blocks private and loopback targets by default so it cannot be aimed at internal networks; " +
	"if you own this server, pass --allow-private (or set ALLOW_PRIVATE=true for brench serve)"

// privateTargetError is a target refused by the private-address rule. It
// unwraps to ErrPrivateAddress.
type privateTargetError struct {
	host string
	ip   string // the private address a name resolved to; empty for literals
	// loopbackOnly: the run allows this machine only (--allow-loopback)
	loopbackOnly bool
	// addr is the address refused, when host is a description ("the proxy
	// 127.0.0.1:8080"); it decides whether --allow-loopback would do
	addr string
}

// LoopbackHint is added to a refusal of a loopback target: the narrower
// switch that allows this machine without the rest of the private network.
const LoopbackHint = "; to allow only this machine, pass --allow-loopback (ALLOW_LOOPBACK=true)"

// loopbackAddr reports whether the refused address is this machine's, so
// --allow-loopback would be enough.
func (e *privateTargetError) loopbackAddr() bool {
	addr := e.ip
	if e.addr != "" {
		addr = e.addr
	} else if addr == "" {
		addr = e.host
	}
	ip := net.ParseIP(addr)
	return (ip != nil && ip.IsLoopback()) || localName(addr)
}

// AllowFlag is the narrowest flag that lets a run refused with err through:
// "--allow-loopback" for one of this machine's addresses (unless the run
// already allows only those), else "--allow-private".
func AllowFlag(err error) string {
	var pe *privateTargetError
	if errors.As(err, &pe) && !pe.loopbackOnly && pe.loopbackAddr() {
		return "--allow-loopback"
	}
	return "--allow-private"
}

func (e *privateTargetError) Error() string {
	what := fmt.Sprintf("%s is a private or loopback address", e.host)
	if e.ip != "" {
		what = fmt.Sprintf("%s resolves to the private address %s", e.host, e.ip)
	}
	if e.loopbackOnly {
		return what + ": only loopback targets are allowed (--allow-loopback); if you own this server, pass --allow-private (or set ALLOW_PRIVATE=true for brench serve)"
	}
	hint := PrivateHint
	if e.loopbackAddr() {
		hint += LoopbackHint
	}
	return what + ": " + hint
}

func (e *privateTargetError) Unwrap() error { return errPrivateAddress }

// checkTarget validates one target URL: scheme, host and the policy's
// private-address rule (literal IPs, localhost names and names that resolve
// to private IPs).
func checkTarget(raw string, p addrPolicy) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("URL is required: give the full address, for example https://example.com/health")
	}
	if err := checkURLTemplate(raw); err != nil {
		return err
	}
	u, err := url.Parse(raw)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("invalid URL %q (%v): write it in full, for example https://example.com/path", RedactTarget(raw), err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		if u.Scheme == "" {
			return fmt.Errorf("URL %q has no scheme: start it with http:// or https://", RedactTarget(raw))
		}
		return fmt.Errorf("URL scheme %q is not supported: brench tests HTTP servers, so use http:// or https://", u.Scheme)
	}
	if u.Host == "" || u.Hostname() == "" {
		return fmt.Errorf("URL %q has no host: write it as %s://HOST[:PORT]/path", RedactTarget(raw), u.Scheme)
	}
	return checkHost(u.Hostname(), p)
}

var validMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true,
	"DELETE": true, "HEAD": true, "OPTIONS": true,
}

const methodList = "GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS"

// maxScenarioSteps bounds a scenario.
const maxScenarioSteps = 20

// ValidateConfig checks user input and enforces safety limits. Every error
// names the setting both as a CLI flag and as a config-file field and says
// what to change.
func ValidateConfig(c models.TestConfig, limits models.Limits) error {
	if c.Requests < 0 {
		return fmt.Errorf("requests is %d: give a positive count, or leave it out for a timed run", c.Requests)
	}
	if err := validateProtocol(c, limits); err != nil {
		return err
	}
	if c.Protocol != "" && c.Protocol != models.ProtocolHTTP {
		// target checked by validateProtocol
	} else if c.Scenario != nil && len(c.Scenario.Steps) > 0 {
		if n := len(c.Scenario.Steps); n > maxScenarioSteps {
			return fmt.Errorf("a scenario can have at most %d steps (got %d): split it into separate runs", maxScenarioSteps, n)
		}
		for i, st := range c.Scenario.Steps {
			at := fmt.Sprintf("scenario.steps[%d]", i)
			if err := checkTarget(st.URL, policyOf(limits)); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			if m := strings.TrimSpace(st.Method); m != "" && !validMethods[strings.ToUpper(m)] {
				return fmt.Errorf("%s: method %q is not supported: use %s", at, st.Method, methodList)
			}
			if st.Weight < 0 {
				return fmt.Errorf("%s: weight is %d: use 0 or more (weights are relative; 0 means the default, 1)", at, st.Weight)
			}
			if len(st.Body) > limits.MaxBodyBytes {
				return fmt.Errorf("%s: body is %d bytes, over the %d-byte limit: send a smaller body or raise MAX_BODY_BYTES", at, len(st.Body), limits.MaxBodyBytes)
			}
		}
	} else {
		if err := checkTarget(c.URL, policyOf(limits)); err != nil {
			return err
		}
		if c.Method != "" && !validMethods[strings.ToUpper(c.Method)] {
			return fmt.Errorf("method %q is not supported (--method/-X, method in a config file): use %s", c.Method, methodList)
		}
	}
	constantRate := c.Executor == models.ExecutorConstantRate || (c.Executor == "" && c.RequestsPerSecond > 0)
	switch c.Executor {
	case "", models.ExecutorClosed, models.ExecutorConstantRate:
	default:
		return fmt.Errorf("unknown executor %q (--executor, executor in a config file): use %q or %q", c.Executor, models.ExecutorClosed, models.ExecutorConstantRate)
	}
	if constantRate {
		// Workers is only the default for maxInFlight here, so 0 is fine.
		if c.RequestsPerSecond < 1 {
			return errors.New("the constant-rate executor needs a rate: add --rate N (requestsPerSecond in a config file)")
		}
		if c.Workers < 0 || c.Workers > limits.MaxWorkers {
			return fmt.Errorf("workers is %d but must be between 0 and %d (--concurrency/-c, workers in a config file); MAX_WORKERS raises the cap", c.Workers, limits.MaxWorkers)
		}
	} else if c.Workers < 1 || c.Workers > limits.MaxWorkers {
		return fmt.Errorf("workers is %d but must be between 1 and %d (--concurrency/-c, workers in a config file); MAX_WORKERS raises the cap", c.Workers, limits.MaxWorkers)
	}
	if maxIF := maxInFlightLimit(limits); c.MaxInFlight < 0 || c.MaxInFlight > maxIF {
		return fmt.Errorf("maxInFlight is %d but must be between 0 and %d (--max-in-flight, maxInFlight in a config file; 0 = workers, or 1000)", c.MaxInFlight, maxIF)
	}
	if c.Arrival != "" {
		if _, err := ParseArrival(c.Arrival); err != nil {
			return fmt.Errorf("%v (--arrival, arrival in a config file)", err)
		}
		if a, _ := ParseArrival(c.Arrival); a != "" && !constantRate {
			return fmt.Errorf("arrival %s shapes a fixed-rate schedule: add --rate N (requestsPerSecond in a config file), or drop --arrival", a)
		}
	}
	if c.Trace || c.TraceURL != "" {
		if err := validateTraceURL(c.TraceURL); err != nil {
			return err
		}
	}
	if c.MaxDialsPerSec < -1 {
		return fmt.Errorf("maxDialsPerSec is %d: use 0 for the default pacing, -1 for no limit or a positive number of new connections per second (--max-dials-per-sec, maxDialsPerSec in a config file)", c.MaxDialsPerSec)
	}
	if c.WarmupSeconds < 0 || c.WarmupSeconds > limits.MaxDurationSeconds {
		return fmt.Errorf("warmup is %ds but must be between 0 and %d seconds (--warmup, warmupSeconds in a config file); MAX_DURATION_SECONDS raises the cap", c.WarmupSeconds, limits.MaxDurationSeconds)
	}
	if err := validateScenarioShape(c.Scenario); err != nil {
		return err
	}
	if err := validateDataConfig(c); err != nil {
		return err
	}
	if err := validateChecks(c); err != nil {
		return err
	}
	if err := validateStages(c); err != nil {
		return err
	}
	if err := validateClientOptions(c, policyOf(limits)); err != nil {
		return err
	}
	if strings.TrimSpace(c.SLO) != "" {
		checks, err := slo.Parse(c.SLO)
		if err != nil {
			return fmt.Errorf("slo: %v (--slo, slo in a config file)", err)
		}
		if err := checkSLOSteps(checks, c); err != nil {
			return err
		}
	} else if c.AbortOnFail {
		return errors.New("--abort-on-fail stops a run on a failed SLO check: give the checks with --slo (or slo: in the config)")
	}
	if c.AbortAfterSeconds < 0 {
		return fmt.Errorf("abortAfterSeconds is %d: it must be 0 (the default, 10s) or more (--abort-after)", c.AbortAfterSeconds)
	}
	if c.DurationSeconds < 1 || c.DurationSeconds > limits.MaxDurationSeconds {
		return fmt.Errorf("duration is %ds but must be between 1 and %d seconds (--duration/-d, durationSeconds in a config file); MAX_DURATION_SECONDS raises the cap", c.DurationSeconds, limits.MaxDurationSeconds)
	}
	if c.RequestsPerSecond < 0 || c.RequestsPerSecond > limits.MaxRPS {
		return fmt.Errorf("rate is %d req/s but must be between 0 and %d (--rate/-r, requestsPerSecond in a config file; 0 = as fast as the workers go); MAX_REQUESTS_PER_SECOND raises the cap, or split the load over machines with --agents", c.RequestsPerSecond, limits.MaxRPS)
	}
	if c.RampUpSeconds < 0 || c.RampUpSeconds > c.DurationSeconds {
		return fmt.Errorf("ramp-up is %ds but must be between 0 and the duration, %ds (--ramp, rampUpSeconds in a config file)", c.RampUpSeconds, c.DurationSeconds)
	}
	if c.TimeoutSeconds < 1 || c.TimeoutSeconds > 60 {
		return fmt.Errorf("timeout is %ds but must be between 1 and 60 seconds (--timeout, timeoutSeconds in a config file)", c.TimeoutSeconds)
	}
	if len(c.Body) > limits.MaxBodyBytes {
		return fmt.Errorf("request body is %d bytes, over the %d-byte limit: send a smaller body or raise MAX_BODY_BYTES", len(c.Body), limits.MaxBodyBytes)
	}
	for k := range c.Headers {
		if strings.TrimSpace(k) == "" {
			return errors.New(`a header has an empty name: write headers as "Name: value" (-H, headers in a config file)`)
		}
	}
	if a := c.Assertions; a != nil {
		if a.MaxP95Ms < 0 || a.MaxP99Ms < 0 || a.MaxP999Ms < 0 || a.MaxAvgMs < 0 {
			return errors.New("assertions: latency limits (maxP95Ms, maxP99Ms, maxP999Ms, maxAvgMs) must be 0 or more milliseconds; 0 means no limit")
		}
		if a.MaxErrorRate < 0 || a.MaxErrorRate > 100 {
			return fmt.Errorf("assertions: maxErrorRate is %v but must be a percentage between 0 and 100", a.MaxErrorRate)
		}
		if a.MinSuccessRate < 0 || a.MinSuccessRate > 100 {
			return fmt.Errorf("assertions: minSuccessRate is %v but must be a percentage between 0 and 100", a.MinSuccessRate)
		}
		if a.MinRPS < 0 {
			return fmt.Errorf("assertions: minRps is %v but must be 0 or more", a.MinRPS)
		}
	}
	return nil
}

var varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validateScenarioShape checks the v2 scenario fields: mode, extract and think time.
func validateScenarioShape(sc *models.Scenario) error {
	if sc == nil {
		return nil
	}
	switch sc.Mode {
	case "", models.ScenarioWeighted, models.ScenarioSequence:
	default:
		return fmt.Errorf("unknown scenario mode %q: use %q (pick one step per iteration by weight) or %q (run every step in order)", sc.Mode, models.ScenarioWeighted, models.ScenarioSequence)
	}
	once := 0
	for _, st := range sc.Steps {
		if st.Once {
			once++
		}
	}
	if once > 0 && once == len(sc.Steps) {
		return errors.New("every scenario step has once: true: leave at least one step without it (once steps only set up each virtual user)")
	}
	for i, st := range sc.Steps {
		if st.ThinkTimeMs < 0 || st.ThinkTimeMs > 60_000 {
			return fmt.Errorf("scenario.steps[%d]: thinkTimeMs is %d but must be between 0 and 60000", i, st.ThinkTimeMs)
		}
		for name, path := range st.Extract {
			if !varName.MatchString(name) {
				return fmt.Errorf("scenario.steps[%d]: extract variable %q must be a plain identifier (letters, digits, _)", i, name)
			}
			if _, err := parseExtract(name, path); err != nil {
				return fmt.Errorf("scenario.steps[%d]: %w", i, err)
			}
		}
	}
	return nil
}

// maxInFlightLimit caps concurrent requests of a constant-rate run.
func maxInFlightLimit(limits models.Limits) int { return max(10*limits.MaxWorkers, 1000) }

// normalizeConfig fills the defaults from the v2 contract so that the config
// stored with the result is the one that actually ran:
//   - executor: constant-rate when a rate is set, else closed
//   - maxInFlight (constant-rate): workers, else 1000
//   - scenario mode: weighted
//   - method GET, timeout from the limits
func normalizeConfig(c models.TestConfig, limits models.Limits) models.TestConfig {
	if c.Method == "" {
		c.Method = "GET"
	}
	c.Method = strings.ToUpper(c.Method)
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = limits.DefaultTimeoutSeconds
		if c.TimeoutSeconds <= 0 {
			c.TimeoutSeconds = 10
		}
	}
	if c.Executor == "" {
		c.Executor = models.ExecutorClosed
		if c.RequestsPerSecond > 0 {
			c.Executor = models.ExecutorConstantRate
		}
	}
	if c.Executor == models.ExecutorConstantRate && c.MaxInFlight == 0 {
		c.MaxInFlight = c.Workers
		if c.MaxInFlight <= 0 {
			c.MaxInFlight = 1000
		}
	}
	if a, err := ParseArrival(c.Arrival); err == nil {
		c.Arrival = a
	}
	if c.TraceURL != "" {
		c.Trace = true
	}
	if c.Scenario != nil {
		sc := *c.Scenario // never mutate the caller's scenario
		if sc.Mode == "" {
			sc.Mode = models.ScenarioWeighted
		}
		c.Scenario = &sc
	}
	return c
}

// concurrency is the most requests a run can have in flight at once.
func concurrency(c models.TestConfig) int {
	if c.Executor == models.ExecutorConstantRate {
		return max(1, c.MaxInFlight)
	}
	return max(1, c.Workers)
}

// lookupIP resolves target names for checkDNSPrivate (a test hook).
var lookupIP = net.LookupIP

func checkDNSPrivate(host string, p addrPolicy) error {
	// skip if host is already an IP (already checked)
	if net.ParseIP(host) != nil {
		return nil
	}
	// best-effort DNS lookup with short timeout; if lookup fails, allow (don't block valid external hosts with transient DNS)
	ips, err := lookupIP(host)
	if err != nil {
		return nil
	}
	for _, ip := range ips {
		if p.blockedIP(ip) {
			return &privateTargetError{host: host, ip: ip.String(), loopbackOnly: p.loopback}
		}
	}
	return nil
}

func isPrivateIP(ip net.IP) bool {
	// Unspecified (0.0.0.0, ::) connects to the local host on Linux and
	// macOS: http://[::]:port/ reached loopback services.
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	// 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7, fe80::/10
	if ip4 := ip.To4(); ip4 != nil {
		switch {
		case ip4[0] == 10:
			return true
		case ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31:
			return true
		case ip4[0] == 192 && ip4[1] == 168:
			return true
		case ip4[0] == 127:
			return true
		case ip4[0] == 0:
			return true
		case ip4[0] == 100 && ip4[1]&0xc0 == 64: // 100.64.0.0/10 shared (CGNAT, Tailscale)
			return true
		}
		return false
	}
	// IPv6 unique local / link local
	if ip.IsPrivate() {
		return true
	}
	if len(ip) == net.IPv6len {
		switch {
		case ip[0] == 0 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b && ip[4] == 0 && ip[5] == 1:
			// 64:ff9b:1::/48, NAT64 local use (RFC 8215): translates to
			// addresses inside this network
			return true
		case ip[0] == 0 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b && allZero(ip[4:12]),
			allZero(ip[:12]):
			// 64:ff9b::/96, the NAT64 well-known prefix (DNS64 networks),
			// and IPv4-compatible ::a.b.c.d: as private as the IPv4
			// address they carry
			return isPrivateIP(net.IP(ip[12:16]))
		}
	}
	return false
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// checkSLOSteps refuses a step filter that names no step of the scenario (or
// a run without one): a typo would otherwise only show up as "not measured"
// after the whole run.
func checkSLOSteps(checks []slo.Check, c models.TestConfig) error {
	var names []string
	if c.Scenario != nil {
		names = StepNames(c)
	}
	for _, ch := range checks {
		if ch.Step == "" {
			continue
		}
		if len(names) == 0 {
			return fmt.Errorf("slo: %s: step= needs a scenario with steps (-f with a scenario)", ch)
		}
		found := 0
		for _, n := range names {
			if n == ch.Step || strings.EqualFold(n, ch.Step) {
				found++
			}
		}
		if found == 0 {
			return fmt.Errorf("slo: %s: no step named %q (steps: %s)", ch, ch.Step, strings.Join(names, ", "))
		}
	}
	return nil
}
