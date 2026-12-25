package server

import (
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/models"
)

// The web report's baseline table (web/js/results.js) writes the same texts
// as internal/baseline.Rows, which the HTML report and the terminal use, and
// the same check rows as the HTML report.
func TestWebBaselineAndChecksMatchGo(t *testing.T) {
	b := sampleBaseline()
	b.Metrics = append(b.Metrics,
		models.BaselineMetric{Name: "p50", Unit: "ms", Baseline: 123.4, Current: 120, Change: -0.0276, P: ptr(0.03), PAdjusted: ptr(0.031), Status: "better", Significant: true},
		models.BaselineMetric{Name: "p95", Unit: "ms", Baseline: 0.5, Current: 0.502, Change: 0.004, P: ptr(0.4), PAdjusted: ptr(0.0612), Status: "unchanged"},
		models.BaselineMetric{Name: "errorRate", Unit: "%", Baseline: 0.1, Current: 1.35, Change: 1.25, Threshold: ptr(1.0), Status: "regression"},
		models.BaselineMetric{Name: "rps", Unit: "req/s", Baseline: 400, Current: 300, Change: -0.25, Threshold: ptr(0.05), Status: "regression"})
	bj, _ := json.Marshal(b)
	checks := []models.CheckStat{{Name: "status is 2xx", Passes: 99999, Fails: 1}, {Step: "login", Name: "json token exists", Passes: 3, Fails: 1}, {Name: "never ran"}}
	cj, _ := json.Marshal(checks)
	out := runWebModule(t, `import { baselineRows, checkRows } from './js/results.js';
console.log(JSON.stringify({ b: baselineRows(`+string(bj)+`), c: checkRows(`+string(cj)+`) }));`)
	var got struct {
		B []struct{ Metric, Baseline, Current, Change, Test, Limit, Status string }
		C []struct {
			Name string
			Pct  string
		}
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := baseline.Rows(*b)
	if len(got.B) != len(want) {
		t.Fatalf("%d rows, want %d", len(got.B), len(want))
	}
	for i, w := range want {
		g := got.B[i]
		if g.Metric != w.Metric || g.Baseline != w.Baseline || g.Current != w.Current || g.Change != w.Change || g.Test != w.Test || g.Limit != w.Limit || g.Status != w.Status {
			t.Errorf("row %d: web %+v\n          Go  %+v", i, g, w)
		}
	}
	fr := loadFixture(t)
	fr.Checks = checks
	page := renderString(t, fr)
	for _, c := range got.C {
		if !strings.Contains(page, html.EscapeString(c.Pct)) || !strings.Contains(page, html.EscapeString(c.Name)) {
			t.Errorf("HTML report lacks web check row %+v", c)
		}
	}
	if got.C[0].Pct != ">99.99%" || got.C[1].Name != "login: json token exists" || got.C[2].Pct != "n/a" {
		t.Errorf("check rows %+v", got.C)
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "js", "report.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, wire := range []string{"${baselineMarkup(v.raw)}", "${checksMarkup(v.raw)}"} {
		if !strings.Contains(string(src), wire) {
			t.Errorf("report.js does not render %s", wire)
		}
	}
}
