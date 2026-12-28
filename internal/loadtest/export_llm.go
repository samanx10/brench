package loadtest

import (
	"net"
	"net/http"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// This file exports the small part of the engine that other benchmark modes
// (brench llm) reuse: the SSRF-guarded HTTP client, target validation and the
// environment record. The histogram type is already exported.

// ErrPrivateAddress is returned when a target or a dialled address is private
// and private targets are not allowed.
var ErrPrivateAddress = errPrivateAddress

// NewGuardedClient returns an HTTP client with the same safety rules as
// `brench run`: private addresses are refused at dial time unless
// allowPrivate, redirects are limited and checked, no ambient proxy, no
// transparent compression. timeout bounds the whole request including the
// streamed body; 0 means no overall timeout.
func NewGuardedClient(allowPrivate bool, conns int, timeout time.Duration) *http.Client {
	secs := int(timeout / time.Second)
	if timeout > 0 && secs == 0 {
		secs = 1
	}
	cfg := models.TestConfig{TimeoutSeconds: secs}
	return newHTTPClient(cfg, models.Limits{AllowPrivate: allowPrivate}, max(1, conns), nil, 0)
}

// NewGuardedClientFor is NewGuardedClient with the address rule of limits
// (AllowPrivate, or AllowLoopback for this machine only).
func NewGuardedClientFor(limits models.Limits, conns int, timeout time.Duration) *http.Client {
	secs := int(timeout / time.Second)
	if timeout > 0 && secs == 0 {
		secs = 1
	}
	cfg := models.TestConfig{TimeoutSeconds: secs}
	l := models.Limits{AllowPrivate: limits.AllowPrivate, AllowLoopback: limits.AllowLoopback}
	return newHTTPClient(cfg, l, max(1, conns), nil, 0)
}

// ValidateTargetFor is ValidateTargetURL with the address rule of limits.
func ValidateTargetFor(raw string, limits models.Limits) error {
	return checkTarget(raw, policyOf(limits))
}

// IsPrivateIP reports whether ip is in a range brench refuses without
// --allow-private (loopback, private, link-local, unspecified, shared).
func IsPrivateIP(ip net.IP) bool { return isPrivateIP(ip) }

// ValidateTargetURL checks scheme and host and, unless allowPrivate, refuses
// localhost, literal private IPs and names that resolve to private IPs.
func ValidateTargetURL(raw string, allowPrivate bool) error {
	return checkTarget(raw, addrPolicy{private: allowPrivate})
}

// Environment describes the load generator (no hostnames, users or IPs).
func Environment() *models.Environment { return environment() }
