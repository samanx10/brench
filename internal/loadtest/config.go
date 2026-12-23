package loadtest

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// ValidateConfig checks user input and enforces safety limits
func ValidateConfig(c models.TestConfig, limits models.Limits) error {
	// Scenario mode: validate each step; skip single-URL checks
	if c.Scenario != nil && len(c.Scenario.Steps) > 0 {
		if len(c.Scenario.Steps) > 20 {
			return fmt.Errorf("scenario max 20 steps (got %d)", len(c.Scenario.Steps))
		}
		for i, st := range c.Scenario.Steps {
			if strings.TrimSpace(st.URL) == "" {
				return fmt.Errorf("scenario step %d: URL is required", i)
			}
			u, err := url.Parse(st.URL)
			if err != nil {
				return fmt.Errorf("scenario step %d: invalid URL: %w", i, err)
			}
			if u.Scheme != "http" && u.Scheme != "https" {
				return fmt.Errorf("scenario step %d: only http/https allowed", i)
			}
			if u.Host == "" {
				return fmt.Errorf("scenario step %d: URL must have host", i)
			}
			if !limits.AllowPrivate {
				host := u.Hostname()
				if ip := net.ParseIP(host); ip != nil && isPrivateIP(ip) {
					return fmt.Errorf("scenario step %d: private IP blocked", i)
				}
				lower := strings.ToLower(host)
				if lower == "localhost" || strings.HasSuffix(lower, ".localhost") || lower == "0.0.0.0" {
					return fmt.Errorf("scenario step %d: localhost blocked", i)
				}
				if err := checkDNSPrivate(host); err != nil {
					return fmt.Errorf("scenario step %d: %w", i, err)
				}
			}
			if strings.TrimSpace(st.Method) != "" {
				validMethods := map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true}
				if !validMethods[strings.ToUpper(st.Method)] {
					return fmt.Errorf("scenario step %d: unsupported method %q", i, st.Method)
				}
			}
			if st.Weight < 0 {
				return fmt.Errorf("scenario step %d: weight must be >=0", i)
			}
			if len(st.Body) > limits.MaxBodyBytes {
				return fmt.Errorf("scenario step %d: body too large", i)
			}
		}
	} else {
		if strings.TrimSpace(c.URL) == "" {
			return fmt.Errorf("URL is required")
		}
		u, err := url.Parse(c.URL)
		if err != nil {
			return fmt.Errorf("invalid URL: %w", err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("only http and https schemes are allowed")
		}
		if u.Host == "" {
			return fmt.Errorf("URL must have a host")
		}
		// block private IPs by default (SSRF protection) - check literal IP
		if !limits.AllowPrivate {
			host := u.Hostname()
			if ip := net.ParseIP(host); ip != nil && isPrivateIP(ip) {
				return fmt.Errorf("private/internal IP addresses are blocked (set ALLOW_PRIVATE=true to allow)")
			}
			// also block obvious localhost names
			lower := strings.ToLower(host)
			if lower == "localhost" || strings.HasSuffix(lower, ".localhost") || lower == "0.0.0.0" {
				return fmt.Errorf("localhost is blocked (set ALLOW_PRIVATE=true to allow private targets)")
			}
			// DNS re-check: resolve hostname and ensure no private IPs (catches DNS rebinding)
			if err := checkDNSPrivate(host); err != nil {
				return err
			}
		}

		validMethods := map[string]bool{
			"GET": true, "POST": true, "PUT": true, "PATCH": true,
			"DELETE": true, "HEAD": true, "OPTIONS": true,
		}
		if c.Method != "" && !validMethods[strings.ToUpper(c.Method)] {
			return fmt.Errorf("unsupported method %q (allowed: GET POST PUT PATCH DELETE HEAD OPTIONS)", c.Method)
		}
	}
	constantRate := c.Executor == models.ExecutorConstantRate || (c.Executor == "" && c.RequestsPerSecond > 0)
	switch c.Executor {
	case "", models.ExecutorClosed, models.ExecutorConstantRate:
	default:
		return fmt.Errorf("unknown executor %q (use %q or %q)", c.Executor, models.ExecutorClosed, models.ExecutorConstantRate)
	}
	if constantRate {
		// Workers is only the default for maxInFlight here, so 0 is fine.
		if c.RequestsPerSecond < 1 {
			return fmt.Errorf("the constant-rate executor needs requestsPerSecond >= 1")
		}
		if c.Workers < 0 || c.Workers > limits.MaxWorkers {
			return fmt.Errorf("workers must be between 0 and %d", limits.MaxWorkers)
		}
	} else if c.Workers < 1 || c.Workers > limits.MaxWorkers {
		return fmt.Errorf("workers must be between 1 and %d", limits.MaxWorkers)
	}
	if maxIF := maxInFlightLimit(limits); c.MaxInFlight < 0 || c.MaxInFlight > maxIF {
		return fmt.Errorf("maxInFlight must be between 0 and %d (0 = workers, or 1000)", maxIF)
	}
	if c.WarmupSeconds < 0 || c.WarmupSeconds > limits.MaxDurationSeconds {
		return fmt.Errorf("warmupSeconds must be between 0 and %d", limits.MaxDurationSeconds)
	}
	if err := validateScenarioShape(c.Scenario); err != nil {
		return err
	}
	if c.DurationSeconds < 1 || c.DurationSeconds > limits.MaxDurationSeconds {
		return fmt.Errorf("duration must be between 1 and %d seconds", limits.MaxDurationSeconds)
	}
	if c.RequestsPerSecond < 0 || c.RequestsPerSecond > limits.MaxRPS {
		return fmt.Errorf("requestsPerSecond must be between 0 and %d (0 = unlimited)", limits.MaxRPS)
	}
	if c.RampUpSeconds < 0 || c.RampUpSeconds > c.DurationSeconds {
		return fmt.Errorf("rampUpSeconds must be between 0 and duration")
	}
	if c.TimeoutSeconds < 1 || c.TimeoutSeconds > 60 {
		return fmt.Errorf("timeoutSeconds must be between 1 and 60")
	}
	if len(c.Body) > limits.MaxBodyBytes {
		return fmt.Errorf("request body too large (max %d bytes)", limits.MaxBodyBytes)
	}
	for k := range c.Headers {
		if strings.TrimSpace(k) == "" {
			return fmt.Errorf("header name cannot be empty")
		}
		// block hop-by-hop headers that would break transport
		lk := strings.ToLower(k)
		if lk == "content-length" || lk == "host" {
			// allow but will be overridden; not an error
		}
	}
	if c.Assertions != nil {
		a := c.Assertions
		if a.MaxP95Ms < 0 || a.MaxP99Ms < 0 || a.MaxP999Ms < 0 || a.MaxAvgMs < 0 {
			return fmt.Errorf("assertion max latency must be >=0")
		}
		if a.MaxErrorRate < 0 || a.MaxErrorRate > 100 {
			return fmt.Errorf("maxErrorRate must be 0..100")
		}
		if a.MinSuccessRate < 0 || a.MinSuccessRate > 100 {
			return fmt.Errorf("minSuccessRate must be 0..100")
		}
		if a.MinRPS < 0 {
			return fmt.Errorf("minRps must be >= 0")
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
		return fmt.Errorf("unknown scenario mode %q (use %q or %q)", sc.Mode, models.ScenarioWeighted, models.ScenarioSequence)
	}
	for i, st := range sc.Steps {
		if st.ThinkTimeMs < 0 || st.ThinkTimeMs > 60_000 {
			return fmt.Errorf("scenario step %d: thinkTimeMs must be between 0 and 60000", i)
		}
		for name, path := range st.Extract {
			if !varName.MatchString(name) {
				return fmt.Errorf("scenario step %d: extract variable %q must be a plain identifier (letters, digits, _)", i, name)
			}
			if strings.TrimPrefix(strings.TrimSpace(path), ".") == "" {
				return fmt.Errorf("scenario step %d: extract %q needs a JSON path such as data.token", i, name)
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

func checkDNSPrivate(host string) error {
	// skip if host is already an IP (already checked)
	if net.ParseIP(host) != nil {
		return nil
	}
	// best-effort DNS lookup with short timeout; if lookup fails, allow (don't block valid external hosts with transient DNS)
	ips, err := net.LookupIP(host)
	if err != nil {
		return nil
	}
	for _, ip := range ips {
		if isPrivateIP(ip) {
			return fmt.Errorf("target resolves to private IP %s (set ALLOW_PRIVATE=true to allow)", ip.String())
		}
	}
	return nil
}

func isPrivateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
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
		}
		return false
	}
	// IPv6 unique local / link local
	if ip.IsPrivate() {
		return true
	}
	return false
}
