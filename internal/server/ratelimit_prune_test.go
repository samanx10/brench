package server

import (
	"fmt"
	"testing"
	"time"
)

// Idle rate-limit keys are dropped: the map stays bounded by recent clients.
func TestRateLimitDropsIdleKeys(t *testing.T) {
	s := newTestServer()
	old := time.Now().Add(-2 * time.Minute)
	s.rlMu.Lock()
	for i := range rlPruneAt + 500 {
		s.rlHits[fmt.Sprintf("10.0.%d.%d", i/250, i%250)] = []time.Time{old}
	}
	s.rlHits["recent"] = []time.Time{time.Now()}
	s.rlMu.Unlock()
	if !s.allow("192.0.2.9", 10) {
		t.Fatal("a new client was refused")
	}
	s.rlMu.Lock()
	n := len(s.rlHits)
	_, recent := s.rlHits["recent"]
	s.rlMu.Unlock()
	if n != 2 || !recent {
		t.Errorf("after the sweep %d keys (recent kept: %v), want 2", n, recent)
	}
}
