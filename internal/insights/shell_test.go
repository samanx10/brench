package insights

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// The no-requests and run-failed findings suggest `brench doctor URL`. The
// URL was printed bare, so http://h/x?a=1&b=2 (or a shared report's crafted
// URL with ;cmd) did something else when the command was pasted.
func TestDoctorSuggestionQuotesTheURL(t *testing.T) {
	r := models.FinalResult{Test: models.Test{Status: models.StatusCompleted, Config: models.TestConfig{URL: "http://h.example/x?a=1&b=$(id)"}}}
	var next string
	for _, f := range Analyze(r).Findings {
		if f.ID == "no-requests" {
			next = f.Next
		}
	}
	if !strings.Contains(next, "`brench doctor 'http://h.example/x?a=1&b=$(id)'`") {
		t.Fatalf("next = %q", next)
	}
	for in, want := range map[string]string{"https://a.example/p": "https://a.example/p", "http://h/{a,b}": "'http://h/{a,b}'", "it's": `'it'\''s'`} {
		if got := shellWord(in); got != want {
			t.Errorf("shellWord(%q) = %q, want %q", in, got, want)
		}
	}
}
