package metrics

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The example Grafana dashboard only queries series brench publishes, so a
// renamed metric cannot leave it silently empty.
func TestGrafanaDashboardUsesPublishedMetrics(t *testing.T) {
	data, err := os.ReadFile("../../examples/grafana/brench-dashboard.json")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		UID    string `json:"uid"`
		Panels []struct {
			Title   string `json:"title"`
			Targets []struct {
				Expr string `json:"expr"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatal(err)
	}
	s := sampleSnapshot()
	fams, _ := NewCollector(func() Snapshot { return s }, Options{Run: "r", Protocol: "http"}).Collect()
	known := map[string]bool{}
	for _, f := range fams {
		known[f.Name] = true
		if f.Kind == HistogramKind {
			known[f.Name+"_bucket"], known[f.Name+"_sum"], known[f.Name+"_count"] = true, true, true
		}
	}
	name := regexp.MustCompile(`brench_[a-z0-9_]+`)
	if d.UID == "" || len(d.Panels) < 8 {
		t.Fatalf("uid %q, %d panels", d.UID, len(d.Panels))
	}
	for _, p := range d.Panels {
		if len(p.Targets) == 0 {
			t.Errorf("panel %q has no query", p.Title)
		}
		for _, tg := range p.Targets {
			for _, m := range name.FindAllString(tg.Expr, -1) {
				if !known[m] {
					t.Errorf("panel %q queries %s, which brench does not publish", p.Title, m)
				}
			}
			if !strings.Contains(tg.Expr, `run=~"$run"`) {
				t.Errorf("panel %q ignores the run variable: %s", p.Title, tg.Expr)
			}
		}
	}
}
