package server

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func renderHTML(t *testing.T, fr models.FinalResult) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// A -n run's stored duration is its safety cap (closed loop, 3600 s) or
// what the schedule needed: the report names the count, not "of the
// planned 1 h".
func TestReportRequestCount(t *testing.T) {
	fr := loadFixture(t)
	fr.Test.Config.Executor = models.ExecutorClosed
	fr.Test.Config.RequestsPerSecond = 0
	fr.Test.Config.DurationSeconds = 3600
	fr.Test.Config.Requests = 500
	fr.Test.Config.Scenario = nil
	fr.Steps = nil
	fr.DurationSec = 0.4
	out := renderHTML(t, fr)
	if strings.Contains(out, "3600") || strings.Contains(out, "planned") {
		t.Errorf("a completed -n run must not read as cut short of 3600 s")
	}
	if !strings.Contains(out, "500 requests (-n)") {
		t.Errorf("setup should say the count")
	}
	fr.Test.Status = models.StatusCancelled
	out = renderHTML(t, fr)
	if !strings.Contains(out, "before the planned 500 requests were done") || strings.Contains(out, "of the planned 1") {
		t.Errorf("cancelled -n run: wrong banner")
	}
}

// In a sequence scenario --rate schedules iterations.
func TestReportSequenceRateUnit(t *testing.T) {
	fr := loadFixture(t)
	fr.Test.Config.Executor = models.ExecutorConstantRate
	fr.Test.Config.RequestsPerSecond = 50
	fr.Test.Config.Scenario = &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{{Name: "a", URL: "http://x/a"}, {Name: "b", URL: "http://x/b"}}}
	out := renderHTML(t, fr)
	if !strings.Contains(out, "50 iterations/s") {
		t.Errorf("rate should be in iterations/s")
	}
}

func TestReportCountNotes(t *testing.T) {
	fr := loadFixture(t)
	fr.Checks = []models.CheckStat{{Name: "json id exists", Fails: 20, Cut: 20}}
	if len(fr.Steps) > 0 {
		fr.Steps[0].ExtractMisses = map[string]int64{"nope": 3}
	}
	fr.Resent = 2
	out := renderHTML(t, fr)
	for _, want := range []string{`<p class="cnote">json id exists: of 20 failures, 20 read a body cut at MAX_RESPONSE_BODY_BYTES</p>`,
		"extract nope found nothing in 3 of", "&#34;&lt;no value&gt;&#34;", "2 requests were sent twice"} {
		if !strings.Contains(out, want) {
			t.Errorf("HTML report is missing %q", want)
		}
	}
}

func TestReportPausedSegmentErrors(t *testing.T) {
	fr := loadFixture(t)
	fr.Controls = []models.ControlEvent{{AtSec: 2.4, Action: "pause"}}
	fr.Segments = []models.LoadSegment{{FromSec: 0, ToSec: 2, Label: "rate 50/s", Windows: 2, Requests: 100, Throughput: 50},
		{Index: 1, FromSec: 3, ToSec: 6, Label: "paused", Paused: true, Windows: 3}}
	out := renderHTML(t, fr)
	if !strings.Contains(out, `<td data-label="Load">paused</td><td class="num r" data-label="Requests">0</td><td class="num r" data-label="req/s">0</td><td class="num r" data-label="Errors">n/a</td>`) {
		i := strings.Index(out, ">paused<")
		t.Errorf("paused row: %s", out[i:min(len(out), i+300)])
	}
}
