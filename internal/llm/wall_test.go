package llm

import (
	"testing"
	"time"
)

// A level that finishes in under half a millisecond must not store a wall
// time of 0 s next to a non-zero tokens/s (TestLLMCommand hit this on a fast
// local server).
func TestAggregateKeepsSubMillisecondWall(t *testing.T) {
	lv := aggregate(1, nil, 300*time.Microsecond)
	if lv.WallSeconds != 0.0003 {
		t.Fatalf("wall %v s, want 0.0003", lv.WallSeconds)
	}
}
