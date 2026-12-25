package llm

import (
	"testing"
	"time"
)

// Two tokens 100 ms apart are 10 tok/s (1/ITL); n/(e2e-ttft) said 20.
func TestPerStreamTokensPerSecCountsTokensAfterTheFirst(t *testing.T) {
	r := result{ok: true, ttft: 100 * time.Millisecond, e2e: 200 * time.Millisecond, gaps: []time.Duration{100 * time.Millisecond}, chunks: 2, outTokens: 2, usage: true}
	if got := aggregate(1, []result{r}, 200*time.Millisecond).PerStreamTokensPerSec.P50; got != 10 {
		t.Fatalf("per-stream tok/s %v, want 10", got)
	}
}
