package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func markdown(t *testing.T, r models.FinalResult) string {
	t.Helper()
	var b bytes.Buffer
	if err := WriteMarkdown(&b, r); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestMarkdownConstantRate(t *testing.T) {
	out := markdown(t, redactResult(fixtureConstantRate()))
	assertContains(t, out,
		"### brench: checkout API ❌ assertions failed",
		"`GET http://127.0.0.1:18090/stall?every=2&for=500`",
		"| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |",
		"| 10,000 | 999.6 req/s | 99.85% |", "**471 ms**", "508 ms",
		"4 scheduled requests dropped", "service-time p99 3.20 ms",
		"> [!WARNING]", "users waited p99 = 471 ms (468 ms of queueing)", "147x worse",
		"**Assertions:** ❌ 1 failed", "- p99 471.00ms > max 200.00ms",
		"<details><summary>Latency distribution</summary>", "```text",
		"| no response | 3 | 0.03% |", "| timeout | 3 |",
		"| DNS | 0.400 ms | 1.10 ms | 12 |",
		"<sub>status completed · brench v0.2.0 · go1.27.2 · darwin/arm64 · 10 CPUs</sub>",
	)
	if strings.Contains(out, "secret-token") || strings.Contains(out, "\x1b[") {
		t.Fatal("markdown leaked a header value or ANSI codes")
	}
	if strings.Count(out, "<details>") != strings.Count(out, "</details>") {
		t.Fatal("unbalanced <details>")
	}
}

func TestMarkdownClosedScenarioAndSchema1(t *testing.T) {
	out := markdown(t, fixtureClosedScenario())
	assertContains(t, out, "### brench: login-create-fetch (2 steps) ✅ assertions passed", "> [!NOTE]", "`--rate N`",
		"<details><summary>Steps</summary>", "| login | 1,000 | 0 | 15.0 ms | 45.0 ms |")
	if strings.Contains(out, "Latency distribution") || strings.Contains(out, "httptrace") {
		t.Error("sections without data must be skipped")
	}
	out = markdown(t, fixtureSchema1())
	assertContains(t, out, "⚠️ cancelled", "| 500 | 100.0 req/s | 100.00% |", "| - |")
}

func TestMarkdownFailedRun(t *testing.T) {
	out := markdown(t, fixtureEmpty())
	assertContains(t, out, "❌ run failed", "**Error:** `dial tcp: connection refused`")
	if strings.Contains(out, "Coordinated omission") {
		t.Error("no omission note without requests")
	}
}

func TestMarkdownEscapesCells(t *testing.T) {
	r := fixtureClosedScenario()
	r.Steps[0].Name = "a|b"
	out := markdown(t, r)
	assertContains(t, out, `| a\|b |`)
}

// TestPrintMarkdown prints the fixture Markdown: BRENCH_PRINT=1 go test -run TestPrintMarkdown -v ./internal/cli
func TestPrintMarkdown(t *testing.T) {
	if os.Getenv("BRENCH_PRINT") == "" {
		t.Skip("set BRENCH_PRINT=1 to print")
	}
	_ = WriteMarkdown(os.Stdout, redactResult(fixtureConstantRate()))
}

// WebSocket and gRPC runs name their records and rate in the Markdown and
// JUnit outputs: the table header, throughput, notes, omission block and the
// protocol note say round trips/calls/messages, never req/s or requests.
func TestMarkdownAndJUnitSpeakTheProtocol(t *testing.T) {
	r := fixtureConstantRate()
	r.Test.Config.Protocol = models.ProtocolGRPC
	r.Test.Config.URL = "127.0.0.1:1"
	r.Test.Config.GRPC = &models.GRPCConfig{Method: "p.S/Chat"}
	r.Test.Config.Scenario = nil
	r.Steps, r.Phases, r.Assertions = nil, nil, nil
	r.Metrics.FailedRequests = 2
	r.Stream = &models.StreamStats{Kind: models.GRPCBidi, Streams: 4, Messages: 10000, MessagesPerSecond: 999.6}
	out := markdown(t, r)
	assertContains(t, out,
		"| Round trips | Throughput | Success |", "| 10,000 | 999.6 round trips/s |",
		"2 failed round trips", "4 scheduled round trips dropped",
		"(send to reply)", "each round trip was due",
		"Each round trip is one message sent and its reply",
		"4 streams, 10,000 round trips, 999.6 messages/s.")
	for _, bad := range []string{"req/s", "requests", "Requests", "Each request"} {
		if strings.Contains(out, bad) {
			t.Errorf("gRPC markdown says %q:\n%s", bad, out)
		}
	}
	var b bytes.Buffer
	if err := WriteJUnit(&b, r); err != nil {
		t.Fatal(err)
	}
	if j := b.String(); !strings.Contains(j, "10,000 round trips in") || !strings.Contains(j, "999.6 round trips/s") || strings.Contains(j, "req/s") || strings.Contains(j, "requests") {
		t.Fatalf("junit:\n%s", j)
	}
}

// An expired MCP session that brench renewed is said in the terminal and
// Markdown step sections, and not otherwise.
func TestReportsSayMCPSessionRenewals(t *testing.T) {
	fr := fixtureClosedScenario()
	for _, out := range []string{render(fr, ReportOptions{}), markdown(t, fr)} {
		if strings.Contains(out, "MCP session") {
			t.Fatal("renewal line without renewals")
		}
	}
	fr.Steps[1].SessionRenewals = 1
	fr.Steps[0].SessionRenewals = 11
	want := "MCP session renewed 12 times: a step got 404 for its Mcp-Session-Id (session expired), so that user ran its once steps again; the 404s count as failed"
	assertContains(t, render(fr, ReportOptions{}), want)
	assertContains(t, markdown(t, fr), want+".")
}
