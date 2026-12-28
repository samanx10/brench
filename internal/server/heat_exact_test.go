package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// heatIntervals: 3 s of requests with per-second band counts, as the engine
// publishes them (second 2 has a slow mode the samples would blur).
func heatIntervals() []models.IntervalStat {
	return []models.IntervalStat{
		{T: 1, Requests: 1000, HeatBand0: 0, Heat: []int64{600, 380, 20}},      // 1-5.6 ms
		{T: 2, Requests: 1000, HeatBand0: 1, Heat: []int64{500, 0, 0, 0, 500}}, // 1.8 ms and 18 ms
		{T: 2.5, Requests: 400, HeatBand0: -1, Heat: []int64{10, 390}},         // a cut-short last window
	}
}

// The heatmap counts every request from the per-second band counts, in the
// HTML report (Go) and the web report (nines.js) alike, and falls back to the
// samples when a window has no counts.
func TestHeatmapExactFromIntervals(t *testing.T) {
	ivs := heatIntervals()
	g := rptHeatFromIntervals(ivs, 3)
	if g == nil || !g.Exact || g.N != 2400 {
		t.Fatalf("grid: %+v", g)
	}
	// bands -1..5 -> decades -1..2 (0.1 ms to 100 ms), 12 rows; 3 columns
	if g.L0 != -1 || g.L1 != 2 || g.Rows != 12 || g.Cols != 3 || g.BinSec != 1 {
		t.Fatalf("layout: L %v-%v rows %d cols %d bin %v", g.L0, g.L1, g.Rows, g.Cols, g.BinSec)
	}
	// second 1, band 5 (17.8-31.6 ms) is row 5+4 = 9
	if g.Counts[1][9] != 500 || g.Counts[1][5] != 500 || g.Counts[0][4] != 600 || g.Counts[2][3] != 10 || g.Max != 600 {
		t.Fatalf("cells: %v max %d", g.Counts, g.Max)
	}
	sum := 0
	for _, col := range g.Counts {
		for _, n := range col {
			sum += n
		}
	}
	if sum != 2400 {
		t.Fatalf("cells add up to %d, want every request (2400)", sum)
	}

	b, _ := json.Marshal(map[string]any{"intervals": ivs})
	got := runWebModule(t, `
const { heatFromIntervals } = await import('./js/nines.js');
const d = `+"JSON.parse(`"+string(b)+"`)"+`;
const h = heatFromIntervals(d.intervals, 3);
process.stdout.write(JSON.stringify({ cols: h.cols, rows: h.rows, colSec: h.colSec, e0: h.e0, e1: h.e1, max: h.max, plotted: h.plotted, exact: h.exact, cells: [...h.cells] }));`)
	var js struct {
		Cols, Rows, Max, Plotted int
		ColSec, E0, E1           float64
		Exact                    bool
		Cells                    []int
	}
	if err := json.Unmarshal([]byte(got), &js); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	if js.Cols != g.Cols || js.Rows != g.Rows || js.ColSec != g.BinSec || js.E0 != g.L0 || js.E1 != g.L1 || js.Max != g.Max || js.Plotted != g.N || !js.Exact {
		t.Fatalf("js %+v, go %+v", js, g)
	}
	for c := range g.Cols {
		for r := range g.Rows {
			if js.Cells[c*g.Rows+r] != g.Counts[c][r] {
				t.Fatalf("cell %d,%d: js %d go %d", c, r, js.Cells[c*g.Rows+r], g.Counts[c][r])
			}
		}
	}

	// a window without counts (an older report): no exact grid, so the
	// report falls back to the samples
	old := heatIntervals()
	old[1].Heat = nil
	if rptHeatFromIntervals(old, 3) != nil {
		t.Fatal("exact grid from a window without counts")
	}
	if s, _, exact := rptHeatSVG(old, nil, 3); s != "" || exact {
		t.Fatal("no samples and no complete counts must draw no heatmap")
	}
	s, n, exact := rptHeatSVG(ivs, nil, 3)
	if !exact || n != 2400 || !strings.Contains(string(s), "every one") {
		t.Fatalf("svg: n %d exact %v", n, exact)
	}
}

// The heatmap and percentile notes of a gRPC report speak of calls, as the
// rest of the report does.
func TestHeatNoteProtocolWords(t *testing.T) {
	fr := models.FinalResult{SchemaVersion: 2, Intervals: heatIntervals(),
		Test: models.Test{ID: "g", Status: models.StatusCompleted, Config: models.TestConfig{URL: "127.0.0.1:1", Protocol: models.ProtocolGRPC, GRPC: &models.GRPCConfig{Method: "a.B/C"}}}}
	fr.Metrics.TotalRequests = 2400
	var b strings.Builder
	if err := RenderReport(&b, fr); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for _, want := range []string{"Every one of the 2,400 calls", "how slow the typical call was"} {
		if !strings.Contains(s, want) {
			t.Errorf("gRPC report lacks %q", want)
		}
	}
	if strings.Contains(s, "darker means more requests") {
		t.Error("gRPC heat note still says requests")
	}
}
