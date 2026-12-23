package loadtest

import (
	"testing"

	"github.com/samanx10/brench/internal/models"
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

func TestValidateConfigV2Fields(t *testing.T) {
	limits := models.DefaultLimits()
	base := models.TestConfig{URL: "https://example.com/", Method: "GET", DurationSeconds: 10, Workers: 10, TimeoutSeconds: 10}
	bad := map[string]func(c *models.TestConfig){
		"unknown executor":           func(c *models.TestConfig) { c.Executor = "poisson" },
		"constant-rate without rate": func(c *models.TestConfig) { c.Executor = models.ExecutorConstantRate },
		"negative maxInFlight":       func(c *models.TestConfig) { c.MaxInFlight = -1 },
		"huge maxInFlight":           func(c *models.TestConfig) { c.MaxInFlight = 1 << 30 },
		"negative warmup":            func(c *models.TestConfig) { c.WarmupSeconds = -1 },
		"negative p99.9 gate":        func(c *models.TestConfig) { c.Assertions = &models.Assertions{MaxP999Ms: -1} },
		"negative minRps gate":       func(c *models.TestConfig) { c.Assertions = &models.Assertions{MinRPS: -1} },
		"unknown scenario mode":      func(c *models.TestConfig) { c.Scenario = scenario("random", models.Step{URL: "https://example.com/"}) },
		"negative think time": func(c *models.TestConfig) {
			c.Scenario = scenario("", models.Step{URL: "https://example.com/", ThinkTimeMs: -1})
		},
		"extract name not identifier": func(c *models.TestConfig) {
			c.Scenario = scenario("", models.Step{URL: "https://example.com/", Extract: map[string]string{"a-b": "id"}})
		},
		"extract without path": func(c *models.TestConfig) {
			c.Scenario = scenario("", models.Step{URL: "https://example.com/", Extract: map[string]string{"id": " "}})
		},
	}
	for name, mut := range bad {
		c := base
		mut(&c)
		if err := ValidateConfig(c, limits); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	good := base
	good.Workers = 0
	good.RequestsPerSecond = 100 // constant-rate: workers only defaults maxInFlight
	good.WarmupSeconds = 5
	good.Scenario = scenario(models.ScenarioSequence, models.Step{URL: "https://example.com/login", Extract: map[string]string{"token": "data.token"}, ThinkTimeMs: 100})
	if err := ValidateConfig(good, limits); err != nil {
		t.Fatalf("valid v2 config rejected: %v", err)
	}
}

func scenario(mode string, steps ...models.Step) *models.Scenario {
	return &models.Scenario{Mode: mode, Steps: steps}
}

func TestNormalizeConfig(t *testing.T) {
	limits := models.DefaultLimits()
	sc := &models.Scenario{Steps: []models.Step{{URL: "https://example.com/"}}}
	c := normalizeConfig(models.TestConfig{URL: "https://example.com/", RequestsPerSecond: 50, Workers: 8, Scenario: sc}, limits)
	if c.Executor != models.ExecutorConstantRate || c.MaxInFlight != 8 || c.Method != "GET" || c.TimeoutSeconds != limits.DefaultTimeoutSeconds {
		t.Fatalf("constant-rate defaults: %+v", c)
	}
	if c.Scenario.Mode != models.ScenarioWeighted || sc.Mode != "" {
		t.Fatalf("scenario mode default must not mutate the caller's scenario")
	}
	c = normalizeConfig(models.TestConfig{URL: "https://example.com/", RequestsPerSecond: 50}, limits)
	if c.MaxInFlight != 1000 {
		t.Fatalf("maxInFlight without workers = %d, want 1000", c.MaxInFlight)
	}
	c = normalizeConfig(models.TestConfig{URL: "https://example.com/", Workers: 4}, limits)
	if c.Executor != models.ExecutorClosed || c.MaxInFlight != 0 {
		t.Fatalf("closed defaults: %+v", c)
	}
}
