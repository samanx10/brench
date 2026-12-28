package loadtest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestExtractMissesCounted: an extract rule that finds nothing in a
// response is counted per step and variable (StepStats.ExtractMisses); the
// next step still goes out, with "<no value>" where the value was, which
// is what the count explains. Every 2nd /get answer lacks the token.
func TestExtractMissesCounted(t *testing.T) {
	var n atomic.Int64
	var mu sync.Mutex
	sent := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/get" {
			if n.Add(1)%2 == 0 {
				fmt.Fprint(w, `{"id": 1}`)
				return
			}
			w.Header().Set("X-Tag", "t")
			fmt.Fprint(w, `{"id": 1, "token": "abc"}`)
			return
		}
		mu.Lock()
		sent[r.URL.Query().Get("t")]++
		mu.Unlock()
	}))
	defer srv.Close()
	for _, opts := range []TransportOptions{{}, {MaxConnsPerHost: 1}} {
		n.Store(0)
		clear(sent)
		cfg := models.TestConfig{DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
			Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
				{Name: "get", URL: srv.URL + "/get", Extract: map[string]string{"tok": "token", "id": "id", "tag": "header:X-Tag", "never": "data.none"}},
				{Name: "use", URL: srv.URL + "/use?t={{.Vars.tok}}"},
			}}}
		fr := runData(t, cfg, 10, func(e *Engine) { e.SetTransportOptions(opts) })
		got := fr.Steps[0].ExtractMisses
		if got["tok"] != 5 || got["tag"] != 5 || got["never"] != 10 || got["id"] != 0 || len(fr.Steps[1].ExtractMisses) != 0 {
			t.Errorf("%+v: misses %v, want tok 5, tag 5, never 10", opts, got)
		}
		mu.Lock()
		if sent["<no value>"] != 5 || sent["abc"] != 5 {
			t.Errorf("%+v: /use got %v", opts, sent)
		}
		mu.Unlock()
	}
}
