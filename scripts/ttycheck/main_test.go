package main

import (
	"strings"
	"testing"
)

// A narrow terminal gets brench's "\r" progress line instead of the
// dashboard: that is in place, not a failure.
func TestProgressLineIsInPlace(t *testing.T) {
	var b strings.Builder
	b.WriteString("brench: GET http://127.0.0.1/\r\n  Ctrl-C to stop\r\n")
	for i := 0; i < 10; i++ {
		b.WriteString("\r\x1b[2K  ░░░░ 1/30s  200 req/s")
	}
	b.WriteString("\r\x1b[K\r\n  Verdict  ok\r\n  Responses\r\n")
	r := analyze([]byte(b.String()), 40, 32, strings.Index(b.String(), "\r\x1b[K\r\n"), 130, "run")
	if !r.inPlace || r.mode != "progress line" || !r.widthOK || !r.reportOK {
		t.Fatalf("mode %q inPlace %v width %v report %v rewinds %d", r.mode, r.inPlace, r.widthOK, r.reportOK, r.rewinds)
	}
}

// Frames that pile up in scrollback still fail, whatever the mode.
func TestStackedFramesFail(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 100; i++ {
		b.WriteString("frame line\r\n")
	}
	r := analyze([]byte(b.String()), 80, 32, -1, -1, "run")
	if r.inPlace {
		t.Fatalf("100 lines on a 32-row screen passed as in place (%d scrolled)", r.liveScrolls)
	}
}

func TestReportMarkersPerKind(t *testing.T) {
	for kind, text := range map[string]string{
		"vs":  "  Verdict  B is slower\r\n  Side by side\r\n",
		"llm": "At concurrency 1: TTFT p50 50ms\r\n  ITL: gap between tokens\r\n",
	} {
		if r := analyze([]byte(text), 80, 32, 0, 130, kind); !r.reportOK {
			t.Errorf("%s report not found", kind)
		}
		if r := analyze([]byte(text), 80, 32, 0, 130, "run"); r.reportOK {
			t.Errorf("%s report passed the run markers", kind)
		}
	}
	for cmd, want := range map[string]string{"brench vs a b": "vs", "brench llm --model x": "llm", "brench run x": "run", "brench http://x": "run", "brench ws ws://x --message hi": "ws", "brench grpc h:1 --plaintext": "grpc"} {
		if got, _ := kindOf("auto", strings.Fields(cmd)); got != want {
			t.Errorf("kindOf(%q) = %s, want %s", cmd, got, want)
		}
	}
}
