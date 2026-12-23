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
		"A closed-loop tool would report p99 =",
		"Your users waited",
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
			if !strings.Contains(out, "Concurrency (closed)") {
				t.Errorf("schema-1 runs with a rate were closed-model throttles")
			}
		}
	}
}
