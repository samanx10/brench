package render

import (
	"bytes"
	"encoding/csv"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func loadRun(t *testing.T, name string) models.FinalResult {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Decode(data)
	if err != nil || d.Run == nil {
		t.Fatalf("%s: %v", name, err)
	}
	return *d.Run
}

func TestWindowsCSV(t *testing.T) {
	r := loadRun(t, "run-constant")
	if len(r.Intervals) == 0 {
		t.Skip("fixture has no intervals")
	}
	var b bytes.Buffer
	if err := RunCSV(&b, r, ""); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows[0], ",") != strings.Join(WindowsCSVHeader, ",") || len(rows) != len(r.Intervals)+1 {
		t.Fatalf("header %v, %d rows for %d windows", rows[0], len(rows), len(r.Intervals))
	}
	x := r.Intervals[0]
	if rows[1][0] != csvFloat(x.T) || rows[1][1] != csvInt(x.Requests) || rows[1][7] != csvFloat(x.P99Ms) {
		t.Errorf("first row %v does not match %+v", rows[1], x)
	}
	if err := WindowsCSV(&b, models.FinalResult{}); !errors.Is(err, ErrNoCSVData) {
		t.Errorf("empty run: %v", err)
	}
}

func TestStepsCSV(t *testing.T) {
	r := models.FinalResult{Steps: []models.StepStats{
		{Name: "GET /a, b", Requests: 10, Failed: 1, Skipped: 2, Latency: models.LatencyStats{P50: 1.5, P99: 9}},
		{Name: "=HYPERLINK(1)", Requests: 3},
	}}
	var b bytes.Buffer
	if err := RunCSV(&b, r, CSVSteps); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[1][0] != "GET /a, b" || rows[1][3] != "2" || rows[1][6] != "1.5" || rows[1][9] != "9" {
		t.Errorf("rows %v", rows)
	}
	if rows[2][0] != "'=HYPERLINK(1)" {
		t.Errorf("formula not neutralised: %q", rows[2][0])
	}
	if err := RunCSV(&b, r, "nope"); err == nil {
		t.Error("unknown table accepted")
	}
	if err := StepsCSV(&b, models.FinalResult{}); !errors.Is(err, ErrNoCSVData) {
		t.Errorf("no steps: %v", err)
	}
}

func TestFindingsMarkdown(t *testing.T) {
	r := loadRun(t, "run-constant")
	var b bytes.Buffer
	if err := RunFindingsMarkdown(&b, r); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"#### What this means", "**Trust: ", "- "} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	r.Metrics.FailedRequests = r.Metrics.TotalRequests / 2
	b.Reset()
	_ = RunFindingsMarkdown(&b, r)
	if !strings.Contains(b.String(), "❌ **") || !strings.Contains(b.String(), "**Next:**") {
		t.Errorf("critical finding not marked:\n%s", b.String())
	}
	b.Reset()
	if err := RunFindingsMarkdown(&b, models.FinalResult{}); err != nil || !strings.Contains(b.String(), "No requests completed") {
		t.Errorf("empty run: %v %q", err, b.String())
	}
}
