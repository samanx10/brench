package render

import (
	"bytes"
	"encoding/csv"
	"errors"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestLLMLevelsCSV(t *testing.T) {
	run := models.LLMRun{Levels: []models.LLMLevel{
		{Concurrency: 4, Requests: 20, OutputTokensPerSec: 145.5, TTFT: models.LatencyStats{P50: 201, P99: 202.3}, WallSeconds: 3.3},
		{Concurrency: 1, Requests: 5, Failed: 1, TokensEstimated: true, OutputTokens: 120},
	}}
	var b bytes.Buffer
	if err := LLMLevelsCSV(&b, run); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || len(rows[0]) != len(LLMLevelsCSVHeader) {
		t.Fatalf("rows = %v", rows)
	}
	if rows[1][0] != "1" || rows[1][2] != "1" || rows[1][13] != "true" || rows[1][11] != "120" {
		t.Errorf("level 1 row: %v", rows[1])
	}
	if rows[2][0] != "4" || rows[2][3] != "201" || rows[2][9] != "145.5" || rows[2][14] != "3.3" {
		t.Errorf("level 4 row: %v", rows[2])
	}
	if err := LLMLevelsCSV(&b, models.LLMRun{}); !errors.Is(err, ErrNoCSVData) {
		t.Errorf("empty run: %v", err)
	}
}
