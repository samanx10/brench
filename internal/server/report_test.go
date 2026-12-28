package server

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func loadFixture(t *testing.T) models.FinalResult {
	t.Helper()
	data, err := os.ReadFile("../../web/fixtures/report-v2.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fr models.FinalResult
	if err := json.Unmarshal(data, &fr); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return fr
}

func TestRenderReportV2Fixture(t *testing.T) {
	fr := loadFixture(t)
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatalf("render: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"Service time p99 (send to response) =",
		"your users waited",
		"p99.9",
		"Per step",
		"create order",
		"Service Unavailable",
		"connection reset",
		"darwin/arm64",
		"<svg",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report is missing %q", want)
		}
	}
	// self-contained: no external resources of any kind
	ext := regexp.MustCompile(`(?i)(src|href)\s*=\s*["']?\s*(https?:)?//|@import|url\(\s*["']?https?:`)
	if m := ext.FindString(out); m != "" {
		t.Errorf("report references an external resource: %q", m)
	}
	if strings.Contains(out, "<script") {
		t.Error("report must not contain scripts")
	}
}

func TestRenderReportEscapesUserStrings(t *testing.T) {
	fr := loadFixture(t)
	fr.Test.Config.Name = `<img src=x onerror=alert(1)>`
	fr.Steps[0].Name = `<script>alert(2)</script>`
	fr.Errors = map[string]int64{`<b>boom</b>`: 1}
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatalf("render: %v", err)
	}
	out := buf.String()
	for _, bad := range []string{"<img src=x", "<script>alert(2)", "<b>boom</b>"} {
		if strings.Contains(out, bad) {
			t.Errorf("unescaped user string in report: %q", bad)
		}
	}
}

func TestRenderReportHidesHeaderValues(t *testing.T) {
	fr := loadFixture(t)
	fr.Test.Config.Headers = map[string]string{"X-Api-Key": "s3cr3t-value"}
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatalf("render: %v", err)
	}
	if strings.Contains(buf.String(), "s3cr3t-value") {
		t.Error("report must not print header values")
	}
	if !strings.Contains(buf.String(), "X-Api-Key") {
		t.Error("report should list header names")
	}
}

func TestRenderReportSchema1AndEmpty(t *testing.T) {
	now := time.Now()
	v1 := models.FinalResult{
		Test:        models.Test{ID: "old1", Status: models.StatusCompleted, CreatedAt: now, Config: models.TestConfig{URL: "https://example.com/", Method: "GET", Workers: 10, DurationSeconds: 5, RequestsPerSecond: 50}},
		Metrics:     models.MetricsSnapshot{TotalRequests: 250, SuccessfulRequests: 250, AvgLatencyMs: 12, P50LatencyMs: 10, P95LatencyMs: 20, P99LatencyMs: 31, MaxLatencyMs: 44},
		DurationSec: 5, SuccessRate: 100, Throughput: 50,
		StatusCodes: map[int]int64{200: 250},
		TimeSeries:  []models.MetricsSnapshot{{ElapsedSeconds: 1, RequestsPerSecond: 49}, {ElapsedSeconds: 2, RequestsPerSecond: 50}},
	}
	for name, fr := range map[string]models.FinalResult{"schema1": v1, "empty": {}} {
		var buf bytes.Buffer
		if err := RenderReport(&buf, fr); err != nil {
			t.Fatalf("%s: render: %v", name, err)
		}
		if name == "schema1" {
			out := buf.String()
			if !strings.Contains(out, "schema 1") || !strings.Contains(out, "Queueing is not visible") {
				t.Errorf("schema-1 report should explain its limits")
			}
			if !strings.Contains(out, `<span class="pill">Concurrency</span>`) {
				t.Errorf("schema-1 runs with a rate were closed-model throttles")
			}
		}
	}
}

// The HTML report must say the same things as the web report for real engine output.
func TestRenderReportMatchesWebWording(t *testing.T) {
	fr := loadFixture(t)
	fr.Test.Status = models.StatusCancelled
	fr.Test.Config.DurationSeconds = 30
	fr.DurationSec = 2.997
	fr.Latency.Count = 600
	fr.Metrics.TotalRequests = 600
	fr.Latency.Min = 0
	fr.Samples = fr.Samples[:0]
	if fr.Phases != nil {
		fr.Phases.DNS.Count = 0
		fr.Phases.NewConns = 0
	}
	if fr.Omission != nil {
		fr.Omission.Verdict = "p99 from the intended send time is 3.0 ms against 2.0 ms of service time, but no request had to wait for a free sender."
	}
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"Stopped early.", "2.997\u202fs of the planned 30\u202fs",
		"low n", "below 1,000, p99.9 is the max",
		"min n/a", "600 requests.",
		"not needed", "Every request reused a connection",
		"Gap at p99", "timer jitter",
		"Executor", "Requests in latency", "Histogram", "HDR, 1 µs unit",
		"1 in 100 requests was slower than this. At scale, that is a lot of people.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report is missing %q", want)
		}
	}
	if strings.Contains(out, "may not be among them") && len(fr.Samples) == 0 {
		t.Error("samples note shown without samples")
	}
}

func TestRptFmtExact(t *testing.T) {
	cases := map[float64]string{501.247: "501.2", 21.663: "21.66", 3.6532: "3.653", 1970.3: "1,970", 0: "0"}
	for in, want := range cases {
		if got := rptFmtMsExact(in); got != want {
			t.Errorf("rptFmtMsExact(%v) = %q, want %q", in, got, want)
		}
	}
	if got := rptFmtSecExact(2.997); got != "2.997\u202fs" {
		t.Errorf("rptFmtSecExact = %q", got)
	}
}

// Sub-millisecond values keep 3 significant figures and are never rounded to 0;
// a recorded 0 latency prints n/a with the clock-step hint.
func TestRptFmtSubMillisecond(t *testing.T) {
	for in, want := range map[float64]string{0.412: "0.412", 0.0371: "0.0371", 0.548: "0.548", 0.5: "0.500", 0.0004: "< 0.001", 0: "0", 1.234: "1.234", 12.34: "12.34", 486.4: "486.4", 14.857: "14.86", 5.8512: "5.851", 0.7114: "0.711", 12345.6: "12,346",
		0.003: "0.003", -0.003: "-0.003", 0.0035: "0.0035", 0.04: "0.040", 0.0012: "0.0012", 0.01: "0.010"} {
		if got := rptFmtMs(in); got != want {
			t.Errorf("rptFmtMs(%v) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[float64]string{0.412: "0.412", 0.0371: "0.0371", 0.0004: "< 0.001", 1.2345: "1.234"} {
		if got := rptFmtMsExact(in); got != want {
			t.Errorf("rptFmtMsExact(%v) = %q, want %q", in, got, want)
		}
	}
	if rptLat(0) != "n/a" || rptLatExact(0) != "n/a" || rptLatU(0.548) != "0.548\u202fms" {
		t.Errorf("rptLat: %q %q %q", rptLat(0), rptLatExact(0), rptLatU(0.548))
	}

	fr := loadFixture(t)
	fr.ServiceTime.P50 = 0
	fr.Phases.TTFB.P50 = 0.548
	fr.Phases.Transfer.P50 = 0
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "0.548\u202fms") {
		t.Error("sub-millisecond phase p50 not printed with 3 significant figures")
	}
	if !strings.Contains(out, `<span class="na" title="Recorded as 0`) {
		t.Error("recorded 0 latency not shown as a hinted n/a")
	}
	if strings.Contains(out, `data-label="Service">0<`) {
		t.Error("service p50 printed as a bare 0")
	}
}

func TestRenderReportAllFailedBanner(t *testing.T) {
	fr := loadFixture(t)
	fr.Metrics.FailedRequests = fr.Metrics.TotalRequests
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Every request failed.") {
		t.Error("missing all-failed banner")
	}
}

func TestRenderReportNeutralOmissionWhenNothingHidden(t *testing.T) {
	fr := loadFixture(t)
	if fr.Omission == nil {
		t.Skip("fixture has no omission block")
	}
	fr.Omission.ServiceP99Ms = 480
	fr.Omission.CorrectedP99Ms = 484
	fr.Omission.HiddenP99Ms = 4
	fr.Omission.Verdict = "No hidden queueing: p99 from the intended send time (484 ms) is within 10% of service time (480 ms), no request waited for a free sender and the target did not stall."
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatalf("render: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "No hidden queueing: p99") {
		t.Error("expected the neutral omission headline")
	}
	if strings.Contains(out, "your users waited") {
		t.Error("a 1% gap must not get the queueing headline")
	}

	// A small gap is not enough: when the engine found a stall, the report
	// must not say "No hidden queueing" and must show the engine's verdict.
	fr.Omission.Verdict = "p99 from the intended send time (484 ms) is within 10% of service time (480 ms): requests went out on schedule, so the slow responses are in service time itself. Service p99 is 80x its p50 (6.00 ms): the target stalled, and requests likely queued inside it."
	buf.Reset()
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatalf("render: %v", err)
	}
	out = buf.String()
	if strings.Contains(out, "No hidden queueing: p99") {
		t.Error("a stall must not get the no-hidden-queueing headline")
	}
	if !strings.Contains(out, "the target stalled") {
		t.Error("the stall verdict must be shown")
	}
}

func TestRptAxisIntAndSecondTicks(t *testing.T) {
	if max, ticks := rptAxisInt(0, 4); max != 1 || len(ticks) != 2 {
		t.Errorf("zero counts: got max %v ticks %v, want 0–1 with two ticks", max, ticks)
	}
	_, ticks := rptAxisInt(3, 4)
	for _, v := range ticks {
		if v != float64(int64(v)) {
			t.Errorf("non-integer tick %v", v)
		}
	}
	for _, xMax := range []float64{2, 3, 4.5, 7, 30} {
		seen := map[float64]bool{}
		for _, x := range rptSecondTicks(xMax) {
			if seen[x] {
				t.Errorf("xMax %v: duplicate tick %v", xMax, x)
			}
			seen[x] = true
		}
	}
}

// The late-start line must say whether leaving late moved p99, and only warn when it did.
func TestRptLateLine(t *testing.T) {
	cases := []struct {
		name                   string
		pct, wait, hidden, svc float64
		jitter, warn           bool
		want                   string
	}{
		{"stall that did not move p99", 25.77, 146, 7, 480, false, false, "Some requests left late (longest wait 146.0\u202fms), not enough to move p99."},
		{"queueing that moved p99", 12, 300, 120, 200, false, true, "enough to add 120.0\u202fms at p99"},
		{"few late starts", 2, 40, 120, 200, false, false, "enough to add"},
		{"none late", 0, 0, 0, 10, false, false, "Every request left on its slot."},
		{"timer jitter", 30, 2, 3, 5, true, false, "timer jitter"},
	}
	for _, c := range cases {
		got, warn := rptLateLine(c.pct, c.wait, c.hidden, c.svc, c.jitter)
		if !strings.Contains(got, c.want) || warn != c.warn {
			t.Errorf("%s: got %q warn=%v, want %q warn=%v", c.name, got, warn, c.want, c.warn)
		}
	}
}

// Charts ship a narrow variant for phones, and an empty dropped axis is not drawn.
func TestRenderReportNarrowChartsAndNoEmptyDroppedAxis(t *testing.T) {
	fr := loadFixture(t)
	for i := range fr.Intervals {
		fr.Intervals[i].Dropped = 0
	}
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Count(out, `class="chart chart-n"`) < 3 || strings.Count(out, `class="chart chart-w"`) < 3 {
		t.Error("charts are missing their wide or narrow variant")
	}
	if !strings.Contains(out, `viewBox="0 0 320 `) {
		t.Error("narrow charts should use a 320-wide viewBox")
	}
	if strings.Contains(out, "dropped (right axis)") {
		t.Error("dropped legend shown although nothing was dropped")
	}
}

func TestRptWhenAndGMT(t *testing.T) {
	for off, want := range map[int]string{0: "GMT", 19800: "GMT+5:30", -14400: "GMT-4", 3600: "GMT+1", -34200: "GMT-9:30"} {
		if got := rptGMT(off); got != want {
			t.Errorf("rptGMT(%d) = %q, want %q", off, got, want)
		}
	}
	orig := time.Local
	defer func() { time.Local = orig }()
	ts := time.Date(2026, 12, 23, 14, 55, 0, 0, time.UTC)
	time.Local = time.FixedZone("IST", 19800)
	if got, want := rptWhen(ts), "23 Dec 2026, 20:25 GMT+5:30 (14:55 UTC)"; got != want {
		t.Errorf("rptWhen IST = %q, want %q", got, want)
	}
	time.Local = time.FixedZone("EDT", -4*3600)
	if got, want := rptWhen(time.Date(2026, 12, 23, 2, 5, 0, 0, time.UTC)), "22 Dec 2026, 22:05 GMT-4 (23 Dec 2026, 02:05 UTC)"; got != want {
		t.Errorf("rptWhen EDT = %q, want %q", got, want)
	}
	time.Local = time.UTC
	if got, want := rptWhen(ts), "23 Dec 2026, 14:55 UTC"; got != want {
		t.Errorf("rptWhen UTC = %q, want %q", got, want)
	}
}

// The skipped column (weighted picks that waited for a value) shows only when
// a run has any, like the terminal and Markdown step tables.
func TestRenderReportSkippedStepsColumn(t *testing.T) {
	fr := loadFixture(t)
	if len(fr.Steps) < 2 {
		t.Fatal("fixture needs steps")
	}
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), ">Skipped<") {
		t.Fatal("skipped column shown for a run without skipped picks")
	}
	fr.Steps[1].Skipped = 1234
	buf.Reset()
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{`<th class="r">Skipped</th>`, `data-label="Skipped">1,234<`, `data-label="Skipped">0<`, "not failures"} {
		if !strings.Contains(out, want) {
			t.Errorf("report is missing %q", want)
		}
	}
	if strings.Contains(out, "MCP session renewed") {
		t.Error("renewal note without renewals")
	}
	fr.Steps[1].SessionRenewals = 3
	buf.Reset()
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "MCP session renewed 3 times") {
		t.Error("report is missing the session renewal note")
	}
}
