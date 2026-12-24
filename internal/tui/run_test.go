package tui

import (
	"fmt"
	"strings"
	"testing"
)

func TestRenderRunGolden(t *testing.T) {
	frames := map[string]RunFrame{"stall": stallFrame(), "closed": closedFrame(), "warmup": warmupFrame()}
	for name, f := range frames {
		for _, w := range []int{60, 80, 120} {
			for _, color := range []bool{false, true} {
				suffix := "plain"
				if color {
					suffix = "color"
				}
				file := fmt.Sprintf("run-%s-%d.%s.txt", name, w, suffix)
				got := RenderRun(f, Options{Width: w, Color: color})
				checkWidth(t, file, got, w)
				if !color && strings.Contains(got, "\x1b") {
					t.Errorf("%s: escape code in plain frame", file)
				}
				if color && StripANSI(got) != RenderRun(f, Options{Width: w}) {
					t.Errorf("%s: colour changes the text, not only its style", file)
				}
				golden(t, file, got+"\n")
			}
		}
	}
}

func TestRenderRunContent(t *testing.T) {
	got := squash(RenderRun(stallFrame(), Options{Width: 80}))
	for _, want := range []string{
		"● live", "62%", "6s / 10s", "4s left",
		"1,000 / 1,000 req/s", "in flight 10 / 10", "backlog 212 waiting",
		"corrected", "0.412 ms", "482 ms", "499 ms", "service", "0.909 ms",
		"queueing adds 481 ms to p99",
		"p99 /s", "req /s", "spread", "errors none",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("frame missing %q\n%s", want, got)
		}
	}
	closed := squash(RenderRun(closedFrame(), Options{Width: 80}))
	for _, want := range []string{"closed loop: queueing is hidden", "connection reset 250", "HTTP 503 1,000", "timeout 40", "1,290 (0.3%)"} {
		if !strings.Contains(closed, want) {
			t.Errorf("closed frame missing %q\n%s", want, closed)
		}
	}
	if strings.Contains(closed, "backlog") || strings.Contains(closed, "corrected") {
		t.Errorf("closed-loop frame must not claim corrected latency or a backlog\n%s", closed)
	}
}

func TestRenderRunHeightAndNarrow(t *testing.T) {
	got := RenderRun(stallFrame(), Options{Width: 30, Height: 10})
	if n := strings.Count(got, "\n") + 1; n != 9 {
		t.Errorf("frame has %d lines, want 9 (Height-1)", n)
	}
	checkWidth(t, "narrow", got, MinWidth)
	wide := RenderRun(stallFrame(), Options{Width: 400})
	checkWidth(t, "wide", wide, MaxWidth)
}

func TestRenderRunStoppingAndDone(t *testing.T) {
	f := stallFrame()
	f.Stopping = true
	if got := RenderRun(f, Options{}); !strings.Contains(got, "● stopping") || !strings.Contains(got, "Ctrl-C again") {
		t.Errorf("stopping frame:\n%s", got)
	}
	f.Done = true
	if got := RenderRun(f, Options{}); !strings.Contains(got, "■ done") {
		t.Errorf("done frame:\n%s", got)
	}
}

// squash collapses runs of spaces so content checks do not depend on column padding.
func squash(s string) string {
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return s
}
