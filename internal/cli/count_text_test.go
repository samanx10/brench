package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// The -n note said "sends 50 requests in 1.414213562s", and "60 requests"
// for a sequence scenario that sent 60 iterations of 3 steps.
func TestCountNote(t *testing.T) {
	if got := fmtNeed(1414213562 * time.Nanosecond); got != "1.414s" {
		t.Errorf("fmtNeed = %s", got)
	}
	seq := models.TestConfig{Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{{URL: "http://x/a"}, {URL: "http://x/b"}}}}
	ws := models.TestConfig{Protocol: models.ProtocolWebSocket, WebSocket: &models.WebSocketConfig{Mode: "echo"}}
	for _, tc := range []struct {
		cfg  models.TestConfig
		n    int64
		want string
	}{
		{models.TestConfig{}, 1500, "1,500 requests"},
		{models.TestConfig{}, 1, "1 request"},
		{seq, 60, "60 iterations"},
		{seq, 1, "1 iteration"},
		{ws, 20, "20 messages"},
	} {
		if got := countText(tc.cfg, tc.n); got != tc.want {
			t.Errorf("countText(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

// --rate 100 --ramp 2s -d 3s averaged 66/s: the header read "fixed rate
// 66 req/s", as if that was the rate asked for.
func TestLoadPartsRampAndStages(t *testing.T) {
	ramp := models.FinalResult{TargetRPS: 66.7, Test: models.Test{Config: models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, RampUpSeconds: 2, MaxInFlight: 1000}}}
	if got := loadParts(ramp)[0]; got != "fixed rate 100 req/s after a 2s ramp, 66 req/s on average (open model)" {
		t.Errorf("ramp: %q", got)
	}
	st := models.FinalResult{TargetRPS: 75, Test: models.Test{Config: models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 100,
		Stages: []models.Stage{{DurationSeconds: 2, Rate: 100}, {DurationSeconds: 2, Rate: 100}}}}}
	if got := loadParts(st)[0]; got != "stages 2s:100,2s:100 (open model), 75 req/s on average" {
		t.Errorf("stages: %q", got)
	}
}

// Checks failed on a cut body or a failed template, an extract that found
// nothing and resent requests: the terminal, Markdown and JUnit say which
// check or step, not only the finding.
func TestReportCountNotes(t *testing.T) {
	r := fixtureConstantRate()
	r.Checks = []models.CheckStat{{Name: "json id exists", Fails: 20, Cut: 20}, {Name: "tmpl", Passes: 1, Fails: 3, TemplateErrors: 3}}
	r.Steps = []models.StepStats{{Name: "login", Requests: 20, ExtractMisses: map[string]int64{"nope": 20}}}
	r.Resent = 7
	out := render(r, ReportOptions{})
	for _, want := range []string{"json id exists: of 20 failures, 20 read a body cut", "3 failed because the check's template failed",
		"extract nope found nothing in 20 of 20", "7 requests were sent twice"} {
		if !strings.Contains(out, want) {
			t.Errorf("terminal report is missing %q", want)
		}
	}
	var md, ju strings.Builder
	if err := WriteMarkdown(&md, r); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- ⚠️ json id exists: of 20 failures", "&lt;no value&gt;", "- ⚠️ 7 requests were sent twice"} {
		if !strings.Contains(md.String(), want) {
			t.Errorf("Markdown is missing %q", want)
		}
	}
	if err := WriteJUnit(&ju, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ju.String(), "tmpl: of 3 failures, 3 failed because the check&#39;s template failed") {
		t.Errorf("JUnit failure text should say why:\n%s", ju.String())
	}
}

// A paused segment sent nothing: its errors read "0%", as if it was healthy.
func TestPausedSegmentErrors(t *testing.T) {
	r := models.FinalResult{
		Test:     models.Test{Status: models.StatusCompleted, Config: models.TestConfig{URL: "http://x/", Executor: models.ExecutorConstantRate, RequestsPerSecond: 50}},
		Metrics:  models.MetricsSnapshot{TotalRequests: 100},
		Controls: []models.ControlEvent{{AtSec: 2.4, Action: "pause"}},
		Segments: []models.LoadSegment{
			{FromSec: 0, ToSec: 2, Label: "rate 50/s", Windows: 2, Requests: 100, Throughput: 50, Latency: &models.LatencyStats{P50: 1, P95: 2, P99: 3}},
			{Index: 1, FromSec: 3, ToSec: 6, Label: "paused", Paused: true, Windows: 3},
		},
	}
	var md strings.Builder
	if err := WriteMarkdown(&md, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md.String(), "| 3-6 | paused | 0.0 | - |") && !strings.Contains(md.String(), "| 3-6 | paused | 0 | - |") {
		t.Errorf("markdown:\n%s", md.String())
	}
	out := render(r, ReportOptions{})
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "paused") && strings.Contains(l, "0.00%") {
			t.Errorf("paused row: %q", l)
		}
	}
}
