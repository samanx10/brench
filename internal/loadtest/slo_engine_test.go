package loadtest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// A run started through the API (serve, MCP) carries TestConfig.SLO only:
// the engine evaluates it, so the result has an slo block without the CLI.
func TestEngineEvaluatesConfigSLO(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5,
		SLO: "error-rate<1%,p99<0.001ms"}
	if err := ValidateConfig(cfg, testLimits()); err != nil {
		t.Fatalf("validate: %v", err)
	}
	fr, _ := runWithOptions(t, cfg, func(*Engine) {})
	if fr.SLO == nil || len(fr.SLO.Checks) != 2 {
		t.Fatalf("slo = %+v, want two checks", fr.SLO)
	}
	if fr.SLO.Pass || !fr.SLO.Checks[0].Pass || fr.SLO.Checks[1].Pass {
		t.Fatalf("slo = %+v: want error-rate met and p99 missed", fr.SLO)
	}
}

func TestValidateConfigRefusesABadSLO(t *testing.T) {
	cfg := models.TestConfig{URL: "http://127.0.0.1:1/", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5, SLO: "p99<fast"}
	err := ValidateConfig(cfg, testLimits())
	if err == nil || !strings.Contains(err.Error(), "slo") {
		t.Fatalf("err = %v, want an slo error", err)
	}
}

func TestEngineLeavesSLOEmptyWithoutSpec(t *testing.T) {
	if EvaluateSLO("  ", models.FinalResult{}) != nil {
		t.Fatal("empty spec gave an slo result")
	}
}
