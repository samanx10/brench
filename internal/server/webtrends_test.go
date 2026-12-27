package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/trend"
)

// The Trends chart (web/js/trendmodel.js) writes each step as
// internal/trend does, marks exactly the significant slowdowns, draws the
// line through the comparable runs only, and keeps every point in its box.
func TestWebTrendModelMatchesGo(t *testing.T) {
	odd := trendRun("other", 2, 40)
	odd.Test.Config.Workers = 50
	untested := trendRun("bare", 5, 15)
	untested.Intervals = nil
	runs := []models.FinalResult{trendRun("r1", 0, 10), trendRun("r2", 1, 10.02), odd, trendRun("r3", 3, 12), trendRun("r4", 4, 15), untested}
	for _, metric := range []string{"p99", "rps", "errors"} {
		tr, err := trend.Of(runs, trend.Target(runs[0]), trend.Options{Metric: metric})
		if err != nil {
			t.Fatal(err)
		}
		tj, _ := json.Marshal(tr)
		out := runWebModule(t, `import { layout, valueText, changeText, testText, pointLabel, ticks } from './js/trendmodel.js';
const tr = `+string(tj)+`;
const L = layout(tr, 600, 240);
console.log(JSON.stringify({
  v: tr.points.map((p) => valueText(tr.metric, p.value)),
  c: tr.points.map((p) => (p.change === undefined ? '' : changeText(tr.metric, p.change))),
  t: tr.points.map((p) => testText(p)),
  slow: L.pts.map((p) => p.slowdown), segs: (L.path.match(/[ML]/g) || []).length,
  inside: L.pts.every((p) => p.x >= L.x0 && p.x <= L.x1 && p.y >= L.y1 - 0.01 && p.y <= L.y0 + 0.01),
  ticks: L.yTicks.map((y) => y.v), label: pointLabel(tr, L.pts[4], '14 Dec'),
  flat: ticks(5, 5),
}));`)
		var got struct {
			V, C, T []string
			Slow    []bool
			Segs    int
			Inside  bool
			Ticks   []float64
			Label   string
			Flat    []float64
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for i, p := range tr.Points {
			wantC := ""
			if p.Change != nil {
				wantC = trend.ChangeText(metric, *p.Change)
			}
			if got.V[i] != trend.ValueText(metric, p.Value) || got.C[i] != wantC || got.T[i] != trend.TestText(p) {
				t.Errorf("%s point %d: web %q %q %q, Go %q %q %q", metric, i, got.V[i], got.C[i], got.T[i], trend.ValueText(metric, p.Value), wantC, trend.TestText(p))
			}
			if want := p.Status == "worse"; got.Slow[i] != want {
				t.Errorf("%s point %d: slowdown %v, status %s", metric, i, got.Slow[i], p.Status)
			}
		}
		if got.Segs != tr.Comparable || !got.Inside {
			t.Errorf("%s: path of %d points (want %d), inside %v", metric, got.Segs, tr.Comparable, got.Inside)
		}
		for i := 1; i < len(got.Ticks); i++ {
			if got.Ticks[i] <= got.Ticks[i-1] {
				t.Errorf("%s: ticks not rising: %v", metric, got.Ticks)
			}
		}
		if len(got.Flat) < 2 || got.Flat[0] >= 5 || got.Flat[len(got.Flat)-1] <= 5 {
			t.Errorf("flat ticks %v", got.Flat)
		}
		if metric == "p99" && (!strings.Contains(got.Label, "Run 5, 14 Dec; p99 30.0 ms; +25% on the run before, significant") || !strings.Contains(got.Label, "significantly worse. Open the run.")) {
			t.Errorf("label %q", got.Label)
		}
	}
}

// The Trends address round-trips and drops what it does not know.
func TestWebTrendsHash(t *testing.T) {
	out := runWebModule(t, `import { parseTrendsHash, trendsHash } from './js/trendmodel.js';
const h = trendsHash({ target: 'GET http://127.0.0.1:1/api?a=1&b=2', metric: 'rps', last: 30 });
console.log(JSON.stringify({ h, back: parseTrendsHash(h), bare: parseTrendsHash('#history/trends'),
  bad: parseTrendsHash('#history/trends?metric=p42&last=9999'), other: parseTrendsHash('#run'), near: parseTrendsHash('#history/trendsx') }));`)
	var got struct {
		H    string
		Back struct {
			Target, Metric string
			Last           int
		}
		Bare, Bad map[string]any
		Other     any
		Near      any
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.HasPrefix(got.H, "#history/trends?target=GET+http") || got.Back.Target != "GET http://127.0.0.1:1/api?a=1&b=2" || got.Back.Metric != "rps" || got.Back.Last != 30 {
		t.Fatalf("round trip %+v", got)
	}
	if got.Bare == nil || len(got.Bare) != 0 || len(got.Bad) != 0 || got.Other != nil || got.Near != nil {
		t.Fatalf("parse: bare %v bad %v other %v near %v", got.Bare, got.Bad, got.Other, got.Near)
	}
}

// The web table names runs like the CLI: shortRunId == trend.ShortID.
func TestWebShortRunIDMatchesGo(t *testing.T) {
	ids := []string{"cli-1798123456789012345", "cli-1798123456700000001", "3f2a9c1e-77aa-4b1c-9d2e-0123456789ab", "short", "cli-1234", ""}
	ij, _ := json.Marshal(ids)
	out := runWebModule(t, `import { shortRunId } from './js/trendmodel.js';
console.log(JSON.stringify(`+string(ij)+`.map(shortRunId)));`)
	var got []string
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for i, id := range ids {
		if got[i] != trend.ShortID(id) {
			t.Errorf("shortRunId(%q) = %q, trend.ShortID = %q", id, got[i], trend.ShortID(id))
		}
	}
}
