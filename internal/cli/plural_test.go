package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestCountOf(t *testing.T) {
	for _, c := range []struct {
		n    int64
		want string
	}{
		{0, "0 connections"}, {1, "1 connection"}, {2, "2 connections"}, {1234, "1,234 connections"},
	} {
		if got := countOf(c.n, "connection"); got != c.want {
			t.Errorf("countOf(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

// A one-connection run says "1 connection" in the header, the verdict and
// the connection line, in the terminal and in Markdown.
func TestOneConnectionReportWording(t *testing.T) {
	r := models.FinalResult{
		Test:       models.Test{ID: "cli-1", Status: models.StatusCompleted, Config: models.TestConfig{URL: "http://127.0.0.1:1/", Method: "GET", Workers: 1, DurationSeconds: 1}},
		Metrics:    models.MetricsSnapshot{TotalRequests: 200, SuccessfulRequests: 200, ActiveWorkers: 1},
		Throughput: 200,
		Latency:    models.LatencyStats{Count: 200, P50: 1, P90: 1, P95: 1, P99: 2, Max: 3},
		Phases:     &models.PhaseStats{NewConns: 1, ConnReusePct: 99.5},
	}
	var term, md bytes.Buffer
	RenderReport(&term, r, ReportOptions{})
	if err := writeMarkdown(&md, r, nil); err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"terminal": term.String(), "markdown": md.String()} {
		if strings.Contains(out, "1 connections") || strings.Contains(out, "1 new connections") {
			t.Errorf("%s report says \"1 connections\":\n%s", name, out)
		}
		if !strings.Contains(out, "1 connection (closed loop)") {
			t.Errorf("%s report lacks \"1 connection (closed loop)\":\n%s", name, out)
		}
	}
}

// brench help help said "no help for help" and exited 2.
func TestHelpHelp(t *testing.T) {
	for _, args := range [][]string{{"help", "help"}, {"help", "--help"}, {"--help", "-h"}} {
		a, out, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitOK || !strings.Contains(out.String(), "Usage:") {
			t.Errorf("%v: exit %d\n%s%s", args, code, out, errb)
		}
	}
}

// brench post URL was "unknown command" with no hint.
func TestLowerCaseMethodHint(t *testing.T) {
	usage(t, "Did you mean 'brench POST https://api.example.com/items name=x'?", "post", "https://api.example.com/items", "name=x")
}
