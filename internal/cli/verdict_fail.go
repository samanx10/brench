package cli

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// A result can finish without measuring anything useful: every request
// failed, or a check failed on every response. Both used to read
// "completed" and exit 0, so a script or a Makefile target passed on a dead
// target or a wrong token. They now get a verdict that says so and exit 1
// (ExitAssertions: the run finished, its result failed), like a missed SLO.

// everyRequestFailed reports a run whose requests all failed.
func everyRequestFailed(r models.FinalResult) bool {
	m := r.Metrics
	return m.TotalRequests > 0 && m.FailedRequests >= m.TotalRequests
}

// failedChecks are the checks that failed on every response they saw.
func failedChecks(r models.FinalResult) []models.CheckStat {
	var out []models.CheckStat
	for _, c := range r.Checks {
		if c.Fails > 0 && c.Passes == 0 {
			out = append(out, c)
		}
	}
	return out
}

// checksFailing counts the checks with any failure.
func checksFailing(r models.FinalResult) int {
	n := 0
	for _, c := range r.Checks {
		if c.Fails > 0 {
			n++
		}
	}
	return n
}

// failureHint is what to do about a run's top failure, in a few words.
func failureHint(r models.FinalResult, top string) string {
	target := r.Test.Config.URL
	if s := r.Test.Config.Scenario; target == "" && s != nil && len(s.Steps) > 0 {
		target = s.Steps[0].URL
	}
	u, _ := url.Parse(target)
	hostPort := ""
	if u != nil && u.Host != "" {
		hostPort = u.Host
		if u.Port() == "" {
			port := "80"
			if u.Scheme == "https" {
				port = "443"
			}
			hostPort = net.JoinHostPort(u.Hostname(), port)
		}
	}
	switch {
	case top == "HTTP 401" || top == "HTTP 403":
		return `check the auth header (-H "Authorization: Bearer $TOKEN")`
	case top == "HTTP 404":
		return "check the URL path"
	case top == "HTTP 405":
		return "check the method (-X)"
	case top == "HTTP 429":
		return "the target is rate-limiting this client: lower --rate or -c"
	case strings.HasPrefix(top, "HTTP 5"):
		return "check the target's logs"
	case strings.HasPrefix(top, "HTTP 4"):
		return "check the method, headers and body"
	case top == "connection refused":
		if hostPort != "" {
			return "is the server running on " + hostPort + "?"
		}
		return "is the server running?"
	case strings.Contains(top, "HTTP response to HTTPS client"):
		if u != nil {
			v := *u
			v.Scheme = "http"
			return "the server speaks plain HTTP: use " + v.Redacted()
		}
		return "the server speaks plain HTTP: use http://"
	case top == "TLS failure":
		return "check the certificate (--cacert FILE, or -k on a test server), or use http:// if the server has no TLS"
	case top == "timeout":
		return "no answer in time: check the server is up, or raise --timeout"
	case top == "DNS failure":
		return "check the host name"
	case strings.HasPrefix(top, "blocked"):
		return "add --allow-private if the target is yours"
	case strings.Contains(top, "closed by server") || top == "connection reset":
		return "the server closed the connection: check it speaks HTTP on that port"
	}
	return "send one request by hand to see why"
}

// shortFailure names an error kind in a few words where the engine's kind
// is long.
func shortFailure(kind string) string {
	if strings.Contains(kind, "HTTP response to HTTPS client") {
		return "plain HTTP answered an https:// URL"
	}
	return kind
}

// failVerdict is the one-line reading of a run whose result failed even
// though it finished, or "".
func failVerdict(r models.FinalResult) string {
	if r.Test.Status == models.StatusFailed {
		return ""
	}
	if everyRequestFailed(r) {
		top := topFailure(r)
		return fmt.Sprintf("every request failed (%s): %s", shortFailure(top), failureHint(r, top))
	}
	if fc := failedChecks(r); len(fc) > 0 {
		first := checkLabel(fc[0])
		if len(fc) == 1 {
			return fmt.Sprintf("%d of %d checks failed on every response: %s", len(fc), len(r.Checks), first)
		}
		return fmt.Sprintf("%d of %d checks failed on every response, first: %s", len(fc), len(r.Checks), first)
	}
	return ""
}

// quietStatus is the status word of the -q line: FAILED when the result
// failed though the run completed.
func quietStatus(r models.FinalResult) string {
	if failVerdict(r) != "" {
		return "FAILED"
	}
	return string(r.Test.Status)
}

// resultFailed reports a finished run whose result fails without any
// --slo: every request failed, or a check failed on every response.
func resultFailed(r models.FinalResult) bool {
	return r.Test.Status != models.StatusFailed && (everyRequestFailed(r) || len(failedChecks(r)) > 0)
}

// manyOrOne picks the singular for exactly one: "1 request", "2 requests".
func manyOrOne(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// measuredText is a run's measured time for the report: "0.02 s", or
// "under 0.01 s" for a few requests on loopback, never "0 s".
func measuredText(sec float64) string {
	if sec > 0 && round2(sec) == 0 {
		return "under 0.01 s"
	}
	return fmtSeconds(round2(sec))
}
