package server

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestLLMReportGoodput(t *testing.T) {
	run := models.LLMRun{Status: "completed", Config: models.LLMConfig{BaseURL: "http://127.0.0.1:8000/v1", Model: "m", Concurrency: []int{1, 8}, SLO: "ttft<500ms", SLOAttainment: 99},
		Levels: []models.LLMLevel{
			{Concurrency: 1, Requests: 10, Good: 10, GoodPct: 100, GoodPerSec: 2, MeetsSLO: true},
			{Concurrency: 8, Requests: 10, Good: 7, GoodPct: 70, GoodPerSec: 5},
		},
		Goodput: &models.LLMGoodput{Spec: "ttft<500ms", Attainment: 99, BestConcurrency: 1, BestGoodPerSec: 2},
		Verdict: "Goodput (ttft<500ms for 99% of requests): the highest concurrency meeting it is 1 (2 good req/s)."}
	var b bytes.Buffer
	if err := RenderLLMReport(&b, run); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, w := range []string{"<th class=\"r\">Good</th>", "Good: requests that met the SLO (ttft&lt;500ms for 99% of requests)", ">70%<", "the highest concurrency meeting it is 1"} {
		if !strings.Contains(out, w) {
			t.Errorf("report missing %q", w)
		}
	}
	run.Goodput = nil
	b.Reset()
	_ = RenderLLMReport(&b, run)
	if strings.Contains(b.String(), "<th class=\"r\">Good</th>") {
		t.Error("Good column without an SLO")
	}
}
