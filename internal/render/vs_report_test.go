package render

import (
	"bytes"
	"encoding/csv"
	"errors"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func vsCSVFixture() models.Comparison {
	return models.Comparison{
		Config: models.VsConfig{LabelA: "old", LabelB: "new", Rounds: 2, RoundSeconds: 5},
		A:      models.VsSide{Label: "old", Rounds: []models.RoundResult{{Index: 1, Throughput: 100, ErrorRate: 1.5, Latency: models.LatencyStats{P50: 4, P99: 9.25}}, {Index: 2, Throughput: 101}}},
		B:      models.VsSide{Label: "new", Rounds: []models.RoundResult{{Index: 1, Throughput: 120, Latency: models.LatencyStats{P99: 5}}}},
		Metrics: []models.VsMetric{
			{Name: "p99", Unit: "ms", LowerIsBetter: true, A: 9.25, B: 5, Ratio: 0.54, CILow: 0.5, CIHigh: 0.6, P: 0.01, Significant: true, Better: "b"},
			{Name: "throughput", Unit: "req/s", A: 100.5, B: 120, Ratio: 1.19, P: 0.2},
		},
	}
}

func TestVsCSV(t *testing.T) {
	c := vsCSVFixture()
	var b bytes.Buffer
	if err := VsCSV(&b, c, CSVMetrics); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil || len(rows) != 3 || len(rows[0]) != len(VsMetricsCSVHeader) {
		t.Fatalf("metrics rows = %v %v", rows, err)
	}
	if strings.Join(rows[1], ",") != "p99,ms,true,9.25,5,0.5405,0.54,0.5,0.6,0.01,true,b" || strings.Join(rows[2], ",") != "throughput,req/s,false,100.5,120,1.194,1.19,0,0,0.2,false," {
		t.Errorf("metrics rows: %v", rows[1:])
	}
	if got := strings.Join(rows[0][3:7], ","); got != "a,b,merged_ratio_b_over_a,median_round_ratio_b_over_a" {
		t.Errorf("ratio columns: %s", got)
	}
	// A zero A has no ratio: the merged column is empty, not Inf.
	z := models.Comparison{Metrics: []models.VsMetric{{Name: "errorRate", Unit: "%", A: 0, B: 2}}}
	b.Reset()
	if err := VsCSV(&b, z, CSVMetrics); err != nil {
		t.Fatal(err)
	}
	if rows, _ := csv.NewReader(&b).ReadAll(); len(rows) != 2 || rows[1][5] != "" {
		t.Errorf("zero A: %v", rows)
	}
	b.Reset()
	if err := VsCSV(&b, c, CSVRounds); err != nil {
		t.Fatal(err)
	}
	rows, _ = csv.NewReader(&b).ReadAll()
	if len(rows) != 4 || rows[1][0] != "a" || rows[1][1] != "old" || rows[1][5] != "1.5" || rows[1][9] != "9.25" || rows[3][0] != "b" || rows[3][4] != "120" || rows[1][3] != "" {
		t.Errorf("rounds rows: %v", rows)
	}
	if err := VsCSV(&b, models.Comparison{}, CSVMetrics); !errors.Is(err, ErrNoCSVData) {
		t.Errorf("empty metrics: %v", err)
	}
	if err := VsCSV(&b, models.Comparison{}, CSVRounds); !errors.Is(err, ErrNoCSVData) {
		t.Errorf("empty rounds: %v", err)
	}
}

// ReadVs reads a comparison in the poster's words.
func TestReadVs(t *testing.T) {
	r := ReadVs(vsCSVFixture())
	if r.Title != "old vs new" || r.Headline != 0 || len(r.Metrics) != 2 {
		t.Fatalf("reading: %+v", r)
	}
	m := r.Metrics[0]
	if m.Label != "p99" || m.A != "9.25 ms" || m.Result != "new 1.9× faster" || m.Winner != "b" || m.CI != "0.50×–0.60×" || m.P != "p = 0.010" {
		t.Errorf("p99: %+v", m)
	}
	if !strings.HasPrefix(r.Verdict, "new is 1.9× faster at p99") || r.Metrics[1].Result != "no significant difference" {
		t.Errorf("verdict %q, throughput %q", r.Verdict, r.Metrics[1].Result)
	}
}
