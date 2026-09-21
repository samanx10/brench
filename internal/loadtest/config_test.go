package loadtest

import (
	"testing"

	"api-benchmark/internal/models"
)

func TestValidateConfig(t *testing.T) {
	limits := models.DefaultLimits()
	base := models.TestConfig{
		URL:               "https://example.com/api",
		Method:            "GET",
		Headers:           map[string]string{},
		Body:              `{"a":1}`,
		DurationSeconds:   10,
		Workers:           10,
		RequestsPerSecond: 0,
		RampUpSeconds:     0,
		TimeoutSeconds:    10,
	}
	if err := ValidateConfig(base, limits); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}

	tests := []struct {
		name string
		mut  func(c *models.TestConfig)
		want string
	}{
		{"empty url", func(c *models.TestConfig) { c.URL = "" }, "URL is required"},
		{"invalid scheme", func(c *models.TestConfig) { c.URL = "ftp://example.com" }, "only http and https"},
		{"invalid method", func(c *models.TestConfig) { c.Method = "TRACE" }, "unsupported method"},
		{"workers 0", func(c *models.TestConfig) { c.Workers = 0 }, "workers must be between"},
		{"workers over max", func(c *models.TestConfig) { c.Workers = 9999 }, "workers must be between"},
		{"duration 0", func(c *models.TestConfig) { c.DurationSeconds = 0 }, "duration must be between"},
		{"rps negative", func(c *models.TestConfig) { c.RequestsPerSecond = -1 }, "requestsPerSecond must be between"},
		{"ramp over duration", func(c *models.TestConfig) { c.RampUpSeconds = 100 }, "rampUpSeconds must be between"},
		{"timeout 0", func(c *models.TestConfig) { c.TimeoutSeconds = 0 }, "timeoutSeconds must be between"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.mut(&c)
			if err := ValidateConfig(c, limits); err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
		})
	}

	// SSRF private IP blocked by default
	t.Run("private IP blocked", func(t *testing.T) {
		c := base
		c.URL = "http://192.168.1.1/admin"
		if err := ValidateConfig(c, limits); err == nil {
			t.Fatalf("expected private IP blocked")
		}
		limitsAllow := limits
		limitsAllow.AllowPrivate = true
		if err := ValidateConfig(c, limitsAllow); err != nil {
			t.Fatalf("with AllowPrivate should pass, got %v", err)
		}
	})

	// body too large
	t.Run("body too large", func(t *testing.T) {
		c := base
		c.Body = string(make([]byte, limits.MaxBodyBytes+1))
		if err := ValidateConfig(c, limits); err == nil {
			t.Fatalf("expected body too large")
		}
	})
}
