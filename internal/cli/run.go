package cli

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"time"

	"api-benchmark/internal/loadtest"
	"api-benchmark/internal/models"

	"gopkg.in/yaml.v3"
)

// RunConfig for headless CLI
type RunConfig struct {
	ConfigPath string
	OutJSON    string
	OutJUnit   string
	Workers    int
	Duration   int
	RPS        int
	URL        string
	Method     string
}

func LoadTestConfig(path string, override RunConfig) (models.TestConfig, error) {
	var cfg models.TestConfig
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read config %w", err)
		}
		// try json first, then yaml
		if err := json.Unmarshal(data, &cfg); err != nil {
			if err2 := yaml.Unmarshal(data, &cfg); err2 != nil {
				return cfg, fmt.Errorf("parse config as json/yaml: %v / %v", err, err2)
			}
		}
	}
	if override.URL != "" {
		cfg.URL = override.URL
	}
	if override.Method != "" {
		cfg.Method = override.Method
	}
	if override.Workers > 0 {
		cfg.Workers = override.Workers
	}
	if override.Duration > 0 {
		cfg.DurationSeconds = override.Duration
	}
	// RPS: -1 means not set, 0 means unlimited, >=0 means explicit
	if override.RPS != -1 {
		cfg.RequestsPerSecond = override.RPS
	}
	return cfg, nil
}

func ExecuteHeadless(cfg models.TestConfig, limits models.Limits, outJSON, outJUnit string) (models.FinalResult, error) {
	// defaults
	if cfg.Method == "" {
		cfg.Method = "GET"
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = limits.DefaultTimeoutSeconds
	}
	if cfg.Headers == nil {
		cfg.Headers = make(map[string]string)
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		return models.FinalResult{}, err
	}
	id := fmt.Sprintf("cli-%d", time.Now().Unix())
	engine := loadtest.NewEngine(id, cfg, limits)
	if err := engine.Start(context.Background()); err != nil {
		return models.FinalResult{}, err
	}
	// wait
	engine.Wait()
	// ensure completed (poll a bit)
	time.Sleep(200 * time.Millisecond)
	result := engine.FinalResult()

	if outJSON != "" {
		data, _ := json.MarshalIndent(result, "", "  ")
		if err := os.WriteFile(outJSON, data, 0644); err != nil {
			return result, fmt.Errorf("write json %w", err)
		}
	}
	if outJUnit != "" {
		if err := WriteJUnit(outJUnit, result); err != nil {
			return result, fmt.Errorf("write junit %w", err)
		}
	}
	return result, nil
}

// JUnit structures
type TestSuite struct {
	XMLName   xml.Name   `xml:"testsuite"`
	Name      string     `xml:"name,attr"`
	Tests     int        `xml:"tests,attr"`
	Failures  int        `xml:"failures,attr"`
	TestCases []TestCase `xml:"testcase"`
}
type TestCase struct {
	XMLName   xml.Name `xml:"testcase"`
	ClassName string   `xml:"classname,attr"`
	Name      string   `xml:"name,attr"`
	Time      string   `xml:"time,attr"`
	Failure   *Failure `xml:"failure,omitempty"`
}
type Failure struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

func WriteJUnit(path string, result models.FinalResult) error {
	passed := true
	failures := []string{}
	if result.Assertions != nil {
		passed = result.Assertions.Passed
		failures = result.Assertions.Failures
	}
	suite := TestSuite{
		Name:  "api-benchmark",
		Tests: 1,
	}
	if !passed {
		suite.Failures = 1
	}
	tc := TestCase{
		ClassName: "benchmark",
		Name:      fmt.Sprintf("%s %s", result.Test.Config.Method, result.Test.Config.URL),
		Time:      fmt.Sprintf("%.3f", result.DurationSec),
	}
	if !passed {
		tc.Failure = &Failure{
			Message: "assertions failed: " + fmt.Sprintf("%v", failures),
			Text:    fmt.Sprintf("Throughput %.1f rps p95 %.1f ms success %.2f%% failures %v", result.Throughput, result.Latency.P95, result.SuccessRate, failures),
		}
	}
	suite.TestCases = []TestCase{tc}
	data, err := xml.MarshalIndent(suite, "", "  ")
	if err != nil {
		return err
	}
	out := []byte(xml.Header + string(data))
	return os.WriteFile(path, out, 0644)
}
