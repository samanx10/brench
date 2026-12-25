package compare

import (
	"strings"
	"testing"
)

// A constant 0.001% error rate on B (1 in 100k) was "significant" against
// a clean A and blocked the winner, although B was 3x slower at p99; the
// message read "failed 0% of requests (A 0%)".
func TestTinyErrorRateDoesNotBlockWinner(t *testing.T) {
	a := sideFrom("A", []float64{1, 1.02, 0.98, 1.01, 0.99, 1}, []float64{100, 100, 100, 100, 100, 100}, 0)
	b := sideFrom("B", []float64{3, 3.1, 2.9, 3.05, 2.95, 3}, []float64{100, 100, 100, 100, 100, 100}, 0.001)
	w, v := Verdict(a, b, Analyze(a, b, 0.05, 0.05), 0.05)
	if w != "a" || strings.Contains(v, "No winner") {
		t.Fatalf("winner %q verdict %q", w, v)
	}
	// A real gap still refuses a winner.
	b = sideFrom("B", []float64{3, 3.1, 2.9, 3.05, 2.95, 3}, []float64{100, 100, 100, 100, 100, 100}, 2)
	if _, v := Verdict(a, b, Analyze(a, b, 0.05, 0.05), 0.05); !strings.Contains(v, "No winner") {
		t.Fatalf("2%% errors: %q", v)
	}
}
