package server

import (
	"encoding/json"
	"testing"

	"github.com/samanx10/brench/internal/compare"
)

// The Compare view reads the frames /ws/compare sends ({type, progress}):
// it used to look for top-level round/status fields, so the line stayed on
// "Starting…" for the whole comparison.
func TestWebCompareProgressLine(t *testing.T) {
	frame := func(p compare.Progress) string {
		b, _ := json.Marshal(compareMessage{Type: "progress", Progress: &p})
		return string(b)
	}
	got := runWebModule(t, `
const c = await import('./js/compare.js');
const cfg = { labelA: 'node', labelB: 'rust', rounds: 3 };
const f = [`+"`"+frame(compare.Progress{Status: "running", Rounds: 3, Steps: 6})+"`"+`,
  `+"`"+frame(compare.Progress{Status: "running", Round: 2, Rounds: 3, Side: "b", Label: "rust", Step: 3, Steps: 6})+"`"+`,
  `+"`"+frame(compare.Progress{Status: "stopping", Round: 2, Rounds: 3, Step: 4, Steps: 6})+"`"+`].map((s) => c.progressLine(JSON.parse(s), cfg));
f.push(c.progressLine({ status: 'running' }, cfg), c.progressLine(null, cfg));
f.push(c.progressLine(JSON.parse(`+"`"+frame(compare.Progress{Status: "running", Round: 1, Rounds: 3, Side: "a", Label: "node", Warmup: true})+"`"+`), cfg));
f.push(c.progressLine(JSON.parse(`+"`"+frame(compare.Progress{Status: "running", Round: 7, Rounds: 30, Side: "b", Label: "rust", Step: 13, Steps: 60, Look: 2, Looks: 5})+"`"+`), cfg));
process.stdout.write(JSON.stringify(f));`)
	var lines []*struct {
		Text string
		Pct  *float64
	}
	if err := json.Unmarshal([]byte(got), &lines); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	want := []string{"Starting…", "Round 2 of 3 · measuring rust", "Stopping after the current side…", "Starting…"}
	for i, w := range want {
		if lines[i] == nil || lines[i].Text != w {
			t.Errorf("line %d = %+v, want %q", i, lines[i], w)
		}
	}
	if lines[1].Pct == nil || *lines[1].Pct != 50 {
		t.Errorf("pct = %v, want 50 (3 of 6 side-rounds)", lines[1].Pct)
	}
	if lines[4] != nil {
		t.Errorf("null frame: %+v", lines[4])
	}
	if lines[5] == nil || lines[5].Text != "Warming up node (not counted)…" {
		t.Errorf("warmup frame: %+v", lines[5])
	}
	// --until-confident: up to the most rounds, and which look is next
	if lines[6] == nil || lines[6].Text != "Round 7 of up to 30 · look 2 of up to 5 · measuring rust" {
		t.Errorf("sequential frame: %+v", lines[6])
	}
}

// An LLM sweep where streams failed says why and what usually fixes it.
func TestWebLLMFailureReasons(t *testing.T) {
	got := runWebModule(t, `
globalThis.MutationObserver = class { observe() {} disconnect() {} };
const l = await import('./js/llm.js');
process.stdout.write(JSON.stringify(l.failureReasons([
  { concurrency: 1, errors: { 'connection refused': 7, cancelled: 3 }, statusCodes: { 200: 4, 404: 2 } },
  { concurrency: 4, errors: { 'connection refused': 1 }, statusCodes: { 401: 5 } },
])));`)
	var rs []struct {
		Reason string
		Count  int
		Fix    string
	}
	if err := json.Unmarshal([]byte(got), &rs); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if len(rs) != 3 || rs[0].Reason != "connection refused" || rs[0].Count != 8 || rs[1].Reason != "HTTP 401" || rs[2].Reason != "HTTP 404" {
		t.Fatalf("reasons = %+v", rs)
	}
	for _, r := range rs {
		if r.Fix == "" {
			t.Errorf("%s has no fix", r.Reason)
		}
	}
}
