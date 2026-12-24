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
