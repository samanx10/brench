package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"api-benchmark/internal/models"
)

func TestLoadTestConfigJSON(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "cfg.json")
	cfg := models.TestConfig{URL: "https://example.com", Method: "GET", Workers: 5, DurationSeconds: 5, TimeoutSeconds: 5}
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(tmp, data, 0644); err != nil { t.Fatal(err) }
	loaded, err := LoadTestConfig(tmp, RunConfig{})
	if err != nil { t.Fatal(err) }
	if loaded.URL != cfg.URL { t.Fatalf("url %s", loaded.URL) }
}

func TestLoadTestConfigYAML(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "cfg.yaml")
	yamlData := "url: https://example.com\nmethod: POST\nworkers: 3\ndurationSeconds: 2\ntimeoutSeconds: 5\n"
	if err := os.WriteFile(tmp, []byte(yamlData), 0644); err != nil { t.Fatal(err) }
	loaded, err := LoadTestConfig(tmp, RunConfig{})
	if err != nil { t.Fatal(err) }
	if loaded.Method != "POST" { t.Fatalf("method %s", loaded.Method) }
	if loaded.Workers != 3 { t.Fatalf("workers %d", loaded.Workers) }
}

func TestLoadTestConfigOverride(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "cfg.json")
	data := []byte(`{"url":"https://a.com","method":"GET","workers":2,"durationSeconds":1,"timeoutSeconds":5}`)
	if err := os.WriteFile(tmp, data, 0644); err != nil { t.Fatal(err) }
	loaded, err := LoadTestConfig(tmp, RunConfig{Workers: 10, RPS: 100, URL: "https://b.com"})
	if err != nil { t.Fatal(err) }
	if loaded.Workers != 10 { t.Fatalf("override workers %d", loaded.Workers) }
	if loaded.RequestsPerSecond != 100 { t.Fatalf("rps %d", loaded.RequestsPerSecond) }
	if loaded.URL != "https://b.com" { t.Fatalf("url %s", loaded.URL) }
}

func TestWriteJUnit(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "out.xml")
	res := models.FinalResult{
		Test: models.Test{Config: models.TestConfig{Method: "GET", URL: "https://example.com"}},
		DurationSec: 1.5,
		Assertions: &models.AssertionResult{Passed: false, Failures: []string{"p95 100 > 10"}},
		Latency: models.LatencyStats{P95: 100},
	}
	if err := WriteJUnit(tmp, res); err != nil { t.Fatal(err) }
	data, _ := os.ReadFile(tmp)
	if len(data) == 0 || string(data[:5]) != "<?xml" {
		t.Fatalf("junit not xml")
	}
}
