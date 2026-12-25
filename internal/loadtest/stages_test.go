package loadtest

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestStagedSchedule(t *testing.T) {
	// 0 -> 100 over 2 s (100 slots), hold 100 for 1 s (100), 100 -> 0 over 2 s (100).
	s := newStagedSchedule([]models.Stage{{DurationSeconds: 2, Rate: 100}, {DurationSeconds: 1, Rate: 100}, {DurationSeconds: 2, Rate: 0}})
	if got := s.countBefore(5 * time.Second); got != 300 {
		t.Fatalf("slots in 5 s = %d, want 300", got)
	}
	for _, c := range []struct {
		t    time.Duration
		want int64
	}{{time.Second, 25}, {2 * time.Second, 100}, {3 * time.Second, 200}, {4 * time.Second, 275}, {time.Hour, 300}} {
		if got := s.countBefore(c.t); math.Abs(float64(got-c.want)) > 1 {
			t.Errorf("countBefore(%v) = %d, want %d", c.t, got, c.want)
		}
	}
	// at is increasing and consistent with countBefore.
	var prev time.Duration
	for k := int64(0); k < 300; k++ {
		a := s.at(k)
		if a < prev || a > 5*time.Second {
			t.Fatalf("at(%d) = %v after %v", k, a, prev)
		}
		prev = a
		if s.countBefore(a) > k || s.countBefore(a+time.Nanosecond) < k+1 {
			t.Fatalf("at(%d) = %v disagrees with countBefore", k, a)
		}
	}
	if s.at(300) != math.MaxInt64 {
		t.Fatalf("slot after the last stage is due at %v", s.at(300))
	}
}

func TestStagedEngineRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 200, Executor: models.ExecutorConstantRate,
		TimeoutSeconds: 5, Stages: []models.Stage{{DurationSeconds: 1, Rate: 200}, {DurationSeconds: 1, Rate: 200}}}
	fr := runEngine(t, cfg)
	sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations
	if sent != 300 { // 100 while ramping 0 -> 200, then 200
		t.Fatalf("sent + dropped = %d, want 300", sent)
	}
	if fr.TargetRPS != 150 {
		t.Fatalf("targetRps = %v, want the scheduled average 150", fr.TargetRPS)
	}
}

func TestValidateStages(t *testing.T) {
	base := models.TestConfig{URL: "http://127.0.0.1/", DurationSeconds: 3, RequestsPerSecond: 10, Executor: models.ExecutorConstantRate, TimeoutSeconds: 5,
		Stages: []models.Stage{{DurationSeconds: 1, Rate: 5}, {DurationSeconds: 2, Rate: 10}}}
	if err := ValidateConfig(base, testLimits()); err != nil {
		t.Fatal(err)
	}
	for want, mod := range map[string]func(c *models.TestConfig){
		"add up to":     func(c *models.TestConfig) { c.DurationSeconds = 4 },
		"highest stage": func(c *models.TestConfig) { c.RequestsPerSecond = 20 },
		"drop --ramp":   func(c *models.TestConfig) { c.RampUpSeconds = 1 },
		"at least 1": func(c *models.TestConfig) {
			c.Stages = []models.Stage{{DurationSeconds: 0, Rate: 10}, {DurationSeconds: 3, Rate: 10}}
		},
		"constant-rate": func(c *models.TestConfig) { c.Executor = models.ExecutorClosed },
		"nothing would": func(c *models.TestConfig) {
			c.Stages = []models.Stage{{DurationSeconds: 3, Rate: 0}}
			c.RequestsPerSecond = 0
		},
	} {
		c := base
		c.Stages = append([]models.Stage(nil), base.Stages...)
		mod(&c)
		err := validateStages(c)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error with %q, got %v", want, err)
		}
	}
}
