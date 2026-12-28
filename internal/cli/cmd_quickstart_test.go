package cli

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestQuickstartEndToEnd starts the built-in demo server on 127.0.0.1, runs
// both models against it and checks the explanation is about those numbers.
func TestQuickstartEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("runs two 1 s benchmarks")
	}
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"quickstart", "--port", "19042", "-d", "1s", "--rate", "200", "--stall-ms", "300", "--both", "--no-live", "--no-color"})
	if code != ExitOK {
		t.Fatalf("exit %d: %s\n%s", code, errb.String(), out.String())
	}
	s := out.String()
	for _, want := range []string{
		"Started a demo server at http://127.0.0.1:19042",
		"Run 1 of 2: closed loop",
		"What these numbers mean",
		"p50 ", "p99 ",
		"Coordinated omission is the mistake this avoids",
		"closed loop, 10 connections   p99",
		"Can you trust this result?",
		"[! ] the server ran on this machine",
		"brench init",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	// both "Same as" commands are quoted (the URL has & in it), and the
	// JSON files quickstart reads back from its temp folder are not
	// announced as written: they are deleted when it ends
	if n := strings.Count(s, `brench "http://127.0.0.1:19042/stall?every=2&for=300"`); n != 2 {
		t.Errorf("%d quoted Same as commands, want 2", n)
	}
	if strings.Contains(errb.String(), "wrote ") {
		t.Errorf("stderr announces a temp file: %s", errb.String())
	}
	if t.Failed() {
		t.Log(s)
	}
}

func TestQuickstartFlags(t *testing.T) {
	for _, bad := range [][]string{
		{"quickstart", "https://example.com"},
		{"quickstart", "--rate", "0"},
		{"quickstart", "-d", "0s"},
		{"quickstart", "--stall-ms", "5000"},
		{"demo", "--bogus"},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(bad); code != ExitUsage {
			t.Errorf("%v: exit %d (%s)", bad, code, errb.String())
		}
	}
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"help", "quickstart"}); code != ExitOK || !strings.Contains(out.String(), "--both") {
		t.Fatalf("help: %d %s", code, out.String())
	}
}

func TestFirstRunIsShort(t *testing.T) {
	a, out, _, _ := testApp(t)
	if code := a.Main(nil); code != ExitOK {
		t.Fatal(code)
	}
	s := out.String()
	if n := strings.Count(s, "\n"); n > 22 {
		t.Errorf("first-run text is %d lines; keep it short", n)
	}
	for _, want := range []string{"brench quickstart", "brench init", "brench help"} {
		if !strings.Contains(s, want) {
			t.Errorf("first run lacks %q", want)
		}
	}
	out.Reset()
	a.Main([]string{"help"})
	if !strings.Contains(out.String(), "brench share-server") || !strings.Contains(out.String(), "brench quickstart") {
		t.Error("brench help should still list every command, new ones included")
	}
	out.Reset()
	if code := a.Main([]string{"help", "glossary"}); code != ExitOK || !strings.Contains(out.String(), "Coordinated omission") {
		t.Errorf("glossary: %d", code)
	}
}

func TestTrustChecks(t *testing.T) {
	var r = sampleTrustResult()
	got := trustChecks(r)
	joined := ""
	for _, c := range got {
		joined += c.mark + " " + c.text + "\n"
	}
	for _, want := range []string{"only 120 requests", "3 requests failed", "5 requests were due but could not be sent", "below the 100 req/s"} {
		if !strings.Contains(joined, want) {
			t.Errorf("trust checks lack %q:\n%s", want, joined)
		}
	}
}

func sampleTrustResult() models.FinalResult {
	r := models.FinalResult{DurationSec: 2, Throughput: 60, TargetRPS: 100, SuccessRate: 97.5}
	r.Latency.Count = 120
	r.Metrics.FailedRequests = 3
	r.Omission = &models.OmissionReport{DroppedIterations: 5}
	return r
}
