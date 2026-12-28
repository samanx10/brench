package loadtest

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// The abort reason read "rps>10rps missed (5rps after ...)".
func TestAbortReasonRateUnit(t *testing.T) {
	got := AbortReason(models.AbortInfo{Check: "rps>10", Actual: 5, Unit: "rps", AtSeconds: 12, Requests: 60})
	if !strings.Contains(got, "rps>10 missed (5 req/s after 60 requests)") {
		t.Errorf("reason %q", got)
	}
	got = AbortReason(models.AbortInfo{Check: "p99<200ms", Actual: 412.5, Unit: "ms", AtSeconds: 3, Requests: 1532})
	if !strings.Contains(got, "p99<200ms missed (412.5ms after 1,532 requests)") {
		t.Errorf("reason %q", got)
	}
}
