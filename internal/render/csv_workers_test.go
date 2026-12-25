package render

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestWindowsCSVWorkersColumn(t *testing.T) {
	r := models.FinalResult{Intervals: []models.IntervalStat{
		{T: 1, Requests: 10, Workers: 2.5},
		{T: 2, Requests: 20, Workers: 4},
	}}
	var b bytes.Buffer
	if err := WindowsCSV(&b, r); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join(WindowsCSVHeader, ",") + ",workers"
	if strings.Join(rows[0], ",") != want {
		t.Fatalf("header %v, want %s", rows[0], want)
	}
	if rows[1][11] != "2.5" || rows[2][11] != "4" {
		t.Errorf("workers column %v / %v", rows[1], rows[2])
	}

	// A run without worker stages keeps the 11 columns.
	r.Intervals[0].Workers, r.Intervals[1].Workers = 0, 0
	b.Reset()
	if err := WindowsCSV(&b, r); err != nil {
		t.Fatal(err)
	}
	rows, _ = csv.NewReader(&b).ReadAll()
	if len(rows[0]) != len(WindowsCSVHeader) || len(rows[1]) != len(WindowsCSVHeader) {
		t.Errorf("plain run got %d columns", len(rows[0]))
	}
}
