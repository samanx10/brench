package loadtest

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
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
	return newHTTPClient(cfg, models.Limits{AllowPrivate: allowPrivate}, max(1, conns), nil)
}

// ValidateTargetURL checks scheme and host and, unless allowPrivate, refuses
// localhost, literal private IPs and names that resolve to private IPs.
func ValidateTargetURL(raw string, allowPrivate bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("URL must start with http:// or https://")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return errors.New("URL has no host")
	}
	if allowPrivate {
		return nil
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return fmt.Errorf("target is localhost: %w (use --allow-private for your own machine)", errPrivateAddress)
	}
	if ip := net.ParseIP(host); ip != nil && isPrivateIP(ip) {
		return fmt.Errorf("target is a private IP: %w (use --allow-private)", errPrivateAddress)
	}
	return checkDNSPrivate(host)
}

// Environment describes the load generator (no hostnames, users or IPs).
func Environment() *models.Environment { return environment() }
