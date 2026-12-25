package compare

import (
	"fmt"
	"strings"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Redact strips secret-looking header values and request bodies from every
// copy of the config in c, so a stored or served comparison never carries
// credentials (AGENTS.md principle 5).
func Redact(c models.Comparison) models.Comparison {
	c.Config.Base = redactConfig(c.Config.Base)
	c.A.Result.Test.Config = redactConfig(c.A.Result.Test.Config)
	c.B.Result.Test.Config = redactConfig(c.B.Result.Test.Config)
	// The targets themselves: URL userinfo and secret-looking query values.
	c.Config.TargetA = loadtest.RedactURL(c.Config.TargetA)
	c.Config.TargetB = loadtest.RedactURL(c.Config.TargetB)
	c.A.Target = loadtest.RedactURL(c.A.Target)
	c.B.Target = loadtest.RedactURL(c.B.Target)
	return c
}

func redactConfig(tc models.TestConfig) models.TestConfig {
	if len(tc.Headers) > 0 {
		h := make(map[string]string, len(tc.Headers))
		for k, v := range tc.Headers {
			if sensitive(k) {
				v = "[redacted]"
			}
			h[k] = v
		}
		tc.Headers = h
	}
	if tc.Body != "" && !strings.HasPrefix(tc.Body, "[redacted: ") { // idempotent
		tc.Body = fmt.Sprintf("[redacted: %d bytes]", len(tc.Body))
	}
	return loadtest.RedactProtocol(loadtest.RedactCredentials(tc))
}

func sensitive(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	for _, part := range []string{"token", "secret", "key", "auth", "session", "password", "signature"} {
		if strings.Contains(n, part) {
			return true
		}
	}
	return false
}
