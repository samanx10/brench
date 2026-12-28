package server

import (
	"encoding/json"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// A run that made no request (a WebSocket subscribe the server never wrote
// to, a run stopped at once) did not "0% succeed": the HTML report and the
// web UI say n/a / — instead.
func TestSuccessRateWithNoRequests(t *testing.T) {
	fr := models.FinalResult{SchemaVersion: 2, Test: models.Test{ID: "z", Status: models.StatusCompleted, Config: models.TestConfig{URL: "ws://127.0.0.1:1/x", Protocol: models.ProtocolWebSocket}}}
	v := buildReportView(fr, nil)
	for _, m := range v.Summary {
		if m.Label == "Success" && m.Value != "n/a" {
			t.Errorf("HTML report success with no requests: %q, want n/a", m.Value)
		}
	}
	fr.Metrics.TotalRequests, fr.Metrics.SuccessfulRequests, fr.SuccessRate = 4, 3, 75
	for _, m := range buildReportView(fr, nil).Summary {
		if m.Label == "Success" && m.Value != "75%" && m.Value != "75.00%" && m.Value != "75.0%" {
			t.Errorf("success with requests: %q", m.Value)
		}
	}

	b, _ := json.Marshal(models.FinalResult{SchemaVersion: 2, Test: fr.Test})
	got := runWebModule(t, `
const { normalize } = await import('./js/normalize.js');
const { fmtPct } = await import('./js/util.js');
const v = normalize(`+"JSON.parse(`"+string(b)+"`)"+`);
process.stdout.write(JSON.stringify({ rate: v.successRate, shown: fmtPct(v.successRate) }));`)
	if got != `{"rate":null,"shown":"—"}` {
		t.Errorf("web: %s", got)
	}
}
