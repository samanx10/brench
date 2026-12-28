package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/render"
)

// A stored -n run carries its count in config.requests (its duration is
// the cap, or what the schedule needed): the terminal line repeats -n N,
// not "-d 3600s".
func TestWebCliRequestCount(t *testing.T) {
	got := runWebModule(t, `
const c = await import('./js/config.js');
const base = { url: 'https://api.example.com/', method: 'GET', headers: {}, body: '', timeoutSeconds: 10 };
const out = {
  closed: c.cliCommand({ ...base, executor: 'closed', workers: 2, durationSeconds: 3600, requests: 200 }, { fromForm: false }),
  capped: c.cliCommand({ ...base, executor: 'closed', workers: 2, durationSeconds: 30, requests: 200 }, { fromForm: false }),
  rate: c.cliCommand({ ...base, executor: 'constant-rate', requestsPerSecond: 100, maxInFlight: 1000, durationSeconds: 2, rampUpSeconds: 2, requests: 50 }, { fromForm: false }),
  plain: c.cliCommand({ ...base, executor: 'closed', workers: 2, durationSeconds: 30 }, { fromForm: false }),
};
process.stdout.write(JSON.stringify(out));`)
	var r map[string]string
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	want := map[string]string{
		"closed": "brench run https://api.example.com/ -c 2 -n 200",
		"capped": "brench run https://api.example.com/ -c 2 -n 200 -d 30s",
		"rate":   "brench run https://api.example.com/ --rate 100 --max-in-flight 1000 -n 50 --ramp 2s",
		"plain":  "brench run https://api.example.com/ -c 2 -d 30s",
	}
	for k, w := range want {
		if r[k] != w {
			t.Errorf("%s:\n got %s\nwant %s", k, r[k], w)
		}
	}
}

// The form's "Stop after" sends requests; at a fixed rate the server gives
// the run the length its schedule needs, as brench run -n --rate does.
func TestCountDuration(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  models.TestConfig
		want int
	}{
		{"rate", models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, DurationSeconds: 10, Requests: 250}, 3},
		{"ramp", models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, RampUpSeconds: 2, DurationSeconds: 10, Requests: 50}, 2},
		{"long", models.TestConfig{RequestsPerSecond: 10, DurationSeconds: 10, Requests: 600}, 60},
		{"closed keeps its cap", models.TestConfig{Executor: models.ExecutorClosed, Workers: 2, DurationSeconds: 3600, Requests: 50}, 3600},
		{"no count", models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, DurationSeconds: 10}, 10},
		{"stages", models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, DurationSeconds: 20, Requests: 50,
			Stages: []models.Stage{{DurationSeconds: 20, Rate: 100}}}, 20},
	} {
		c := tc.cfg
		countDuration(&c)
		if c.DurationSeconds != tc.want {
			t.Errorf("%s: duration %d, want %d", tc.name, c.DurationSeconds, tc.want)
		}
	}
}

// A 3-step sequence scenario reached 150 req/s, which is 50 iterations/s:
// a suggested --rate starts from iterations, and a -n run's setup names
// its count instead of its cap.
func TestWebSequenceRateAndCount(t *testing.T) {
	got := runWebModule(t, `
const { normalize } = await import('./js/normalize.js');
const { whatNext } = await import('./js/summary.js');
const steps = [{ name: 'a', url: 'http://x/a' }, { name: 'b', url: 'http://x/b' }, { name: 'c', url: 'http://x/c' }];
const r = { schemaVersion: 2, throughput: 150, metrics: { totalRequests: 1500, successfulRequests: 1500, failedRequests: 0 },
  test: { status: 'cancelled', config: { executor: 'closed', workers: 4, durationSeconds: 3600, requests: 500, scenario: { mode: 'sequence', steps } } },
  steps: [{ requests: 500 }, { requests: 500 }, { requests: 500 }], durationSec: 10, latency: { p50: 1, p99: 2, count: 1500 } };
const v = normalize(r);
const next = whatNext(v, { findings: [{ id: 'closed-loop', severity: 'info' }] });
process.stdout.write(JSON.stringify({ unit: v.rateUnit, planned: v.plannedSec, count: v.count, rt: v.rateThroughput, fixed: next.find((n) => n.id === 'fixed') }));`)
	var r struct {
		Unit    string
		Planned float64
		Count   int
		RT      float64
		Fixed   struct {
			Label string
			Patch struct{ RequestsPerSecond int }
		}
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if r.Unit != "iterations/s" || r.Planned != 0 || r.Count != 500 || r.RT != 50 {
		t.Errorf("view: %+v", r)
	}
	if r.Fixed.Patch.RequestsPerSecond != 40 || r.Fixed.Label != "Try a fixed rate of 40 iterations/s" {
		t.Errorf("fixed-rate suggestion: %+v", r.Fixed)
	}
}

// The web report's count notes are the same sentences as the terminal,
// Markdown and HTML reports' (internal/render).
func TestWebCountNotesMatchRender(t *testing.T) {
	cs := []models.CheckStat{{Step: "login", Name: "json id exists", Fails: 1200, Cut: 1200}, {Name: "tmpl", Fails: 5, TemplateErrors: 3, Cut: 1}, {Name: "ok", Passes: 3}}
	steps := []models.StepStats{{Name: "login", Requests: 1, ExtractMisses: map[string]int64{"token": 1, "nope": 1}}}
	in, _ := json.Marshal(map[string]any{"checks": cs, "steps": steps, "resent": 1234})
	got := runWebModule(t, `
const m = await import('./js/results.js');
const r = `+string(in)+`;
process.stdout.write(JSON.stringify({ checks: m.checkNotes(r.checks), seq: m.extractNotes(r.steps, 'sequence'), weighted: m.extractNotes(r.steps, 'weighted'), resent: m.resentNote(r) }));`)
	var r struct {
		Checks, Seq, Weighted []string
		Resent                string
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	eq := func(name string, a, b []string) {
		if strings.Join(a, "\n") != strings.Join(b, "\n") {
			t.Errorf("%s:\n web %q\n  go %q", name, a, b)
		}
	}
	eq("checks", r.Checks, render.CheckNotes(cs))
	eq("sequence", r.Seq, render.ExtractNotes(steps, models.ScenarioSequence))
	eq("weighted", r.Weighted, render.ExtractNotes(steps, models.ScenarioWeighted))
	eq("resent", []string{r.Resent}, []string{render.ResentNote(models.FinalResult{Resent: 1234})})
}

// A -n run's live view counts toward its count, not toward the 3600 s cap.
func TestWebLiveCount(t *testing.T) {
	got := runWebModule(t, `
const { countOf } = await import('./js/live.js');
const steps = [{ url: 'http://x/a', once: true }, { url: 'http://x/b' }, { url: 'http://x/c' }];
process.stdout.write(JSON.stringify([countOf({ requests: 400 }), countOf({ requests: 50, scenario: { mode: 'sequence', steps } }), countOf({ durationSeconds: 10 }), countOf({ requests: 1, protocol: 'grpc' })]));`)
	want := `[{"n":400,"per":1,"noun":"requests"},{"n":50,"per":2,"noun":"iterations"},{"n":0,"per":1,"noun":"requests"},{"n":1,"per":1,"noun":"call"}]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A blocked 10.x target was told to restart with --allow-loopback, which
// does not allow it.
func TestWebErrorFixNamesTheFlagThatHelps(t *testing.T) {
	got := runWebModule(t, `
const { errorFix } = await import('./js/live.js');
const m = '10.1.2.3 is a private or loopback address';
process.stdout.write(JSON.stringify([errorFix(m, 'http://10.1.2.3/'), errorFix(m, 'http://127.0.0.1:8080/'), errorFix(m)]));`)
	var r []string
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if !strings.Contains(r[0], "--allow-private (your network)") || strings.Contains(r[0], "--allow-loopback") {
		t.Errorf("private: %s", r[0])
	}
	if !strings.Contains(r[1], "--allow-loopback (this machine only)") || strings.Contains(r[1], "--allow-private") {
		t.Errorf("loopback: %s", r[1])
	}
	if !strings.Contains(r[2], "--allow-loopback") || !strings.Contains(r[2], "--allow-private") {
		t.Errorf("unknown target: %s", r[2])
	}
}

// An until-confident comparison with no p99 answer said "no metric
// differed" above a table marking p50 significant.
func TestWebCompareNoWinnerHint(t *testing.T) {
	got := runWebModule(t, `
const { noWinnerHint } = await import('./js/compare.js');
const p50 = { name: 'p50', significant: true, better: 'a' }, p99 = { name: 'p99', significant: false, better: '' };
process.stdout.write(JSON.stringify([
  noWinnerHint({ winner: 'none', sequential: { looks: 2 }, metrics: [p50, p99] }),
  noWinnerHint({ winner: 'none', metrics: [p50, { name: 'throughput', significant: true, better: 'b' }] }),
  noWinnerHint({ winner: 'none', metrics: [p99] }),
]));`)
	var r []string
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if !strings.HasPrefix(r[0], "No winner on p99") || !strings.Contains(r[0], "p50 differed significantly") {
		t.Errorf("until-confident: %s", r[0])
	}
	if !strings.Contains(r[1], "p50, Throughput differed significantly, but not all in one side's favour") {
		t.Errorf("mixed: %s", r[1])
	}
	if !strings.HasPrefix(r[2], "Neither side won") {
		t.Errorf("none: %s", r[2])
	}
}
