package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestLLMLevelsCSVGoodput(t *testing.T) {
	run := models.LLMRun{Levels: []models.LLMLevel{{Concurrency: 4, Requests: 10, Good: 9, GoodPct: 90, GoodPerSec: 4.5, GoodTokensPerSec: 120, MeetsSLO: false}}}
	var b bytes.Buffer
	if err := LLMLevelsCSV(&b, run); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "good") {
		t.Fatalf("goodput columns without an SLO:\n%s", b.String())
	}
	run.Goodput = &models.LLMGoodput{Spec: "ttft<500ms", Attainment: 99}
	b.Reset()
	if err := LLMLevelsCSV(&b, run); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if !strings.HasSuffix(lines[0], ",wall_s,good,good_pct,good_per_s,good_tok_per_s,meets_slo") || !strings.HasSuffix(lines[1], ",9,90,4.5,120,false") {
		t.Fatalf("csv:\n%s", b.String())
	}
}
