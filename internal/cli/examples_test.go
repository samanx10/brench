package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// TestExamples parses every file in examples/ strictly (unknown fields fail)
// and validates it against the default safety limits, so the examples can
// never drift from the config format.
func TestExamples(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "examples", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 5 {
		t.Fatalf("expected the examples directory, found %d files", len(files))
	}
	seen := map[string]bool{}
	for _, f := range files {
		ext := filepath.Ext(f)
		if ext != ".yaml" && ext != ".yml" && ext != ".json" {
			continue
		}
		t.Run(filepath.Base(f), func(t *testing.T) {
			cfg, err := LoadConfigFile(f)
			if err != nil {
				t.Fatal(err)
			}
			o := runOptions{configPath: f, allowPrivate: true, set: map[string]bool{}}
			full, limits, _, err := o.testConfig(func(string) string { return "" })
			if err != nil {
				t.Fatal(err)
			}
			if err := loadtest.ValidateConfig(full, limits); err != nil {
				t.Fatal(err)
			}
			if cfg.Name == "" {
				t.Error("every example sets name")
			}
			if cfg.Assertions == nil {
				t.Error("every example shows assertions")
			}
			data, _ := os.ReadFile(f)
			if strings.Contains(string(data), "api-benchmark") || strings.Contains(string(data), "httpbin.org") {
				t.Error("stale reference to api-benchmark or a third-party target")
			}
			seen[effectiveExecutor(full)] = true
			if full.Scenario != nil {
				mode := full.Scenario.Mode
				if mode == "" {
					mode = models.ScenarioWeighted
				}
				seen[mode] = true
			}
		})
	}
	for _, want := range []string{models.ExecutorClosed, models.ExecutorConstantRate, models.ScenarioWeighted, models.ScenarioSequence} {
		if !seen[want] {
			t.Errorf("no example covers %q", want)
		}
	}
}
