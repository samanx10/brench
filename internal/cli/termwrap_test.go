package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/tui"
)

func TestMsgWrapperWrapsOnWords(t *testing.T) {
	var b bytes.Buffer
	m := &msgWrapper{w: &b, width: func() int { return 59 }}
	msg := "brench: websocket echo mode needs a message to send: add --message TEXT or --message-file PATH (websocket.message in a config file)\nRun 'brench help ws' for usage.\n"
	m.Write([]byte(msg))
	got := b.String()
	want := "brench: websocket echo mode needs a message to send: add\n  --message TEXT or --message-file PATH (websocket.message\n  in a config file)\nRun 'brench help ws' for usage.\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	for _, l := range strings.Split(got, "\n") {
		if len(l) > 59 {
			t.Errorf("line wider than 59: %q", l)
		}
	}
}

func TestMsgWrapperPassesThrough(t *testing.T) {
	long := strings.Repeat("word ", 30)
	for _, in := range []string{
		"\r\x1b[2K" + long,                // progress line
		"\x1b[3A" + long + "\n",           // dashboard cursor movement
		long,                              // partial write (a prompt)
		"::error title=x::" + long + "\n", // GitHub annotation
		"  brench run https://example.com/ -c 50 -d 10s --rate 100 --slo 'p99<200ms' --allow-private\n",
	} {
		var b bytes.Buffer
		m := &msgWrapper{w: &b, width: func() int { return 40 }}
		m.Write([]byte(in))
		if b.String() != in {
			t.Errorf("changed %q to %q", in, b.String())
		}
	}
}

func TestMsgWrapperKeepsQuotedCommand(t *testing.T) {
	var b bytes.Buffer
	m := &msgWrapper{w: &b, width: func() int { return 40 }}
	m.Write([]byte("brench: something went wrong here, so run 'brench help run' for usage\n"))
	if !strings.Contains(b.String(), "'brench help run'") {
		t.Fatalf("quoted command split: %q", b.String())
	}
}

func TestMsgWrapperStartsAfterPartialWrite(t *testing.T) {
	var b bytes.Buffer
	m := &msgWrapper{w: &b, width: func() int { return 30 }}
	m.Write([]byte("brench import: "))
	m.Write([]byte("unknown format with a long explanation\n"))
	for _, l := range strings.Split(b.String(), "\n") {
		if len(l) > 30 {
			t.Errorf("line wider than 30: %q", l)
		}
	}
}

func TestInitCleanAnswer(t *testing.T) {
	for in, want := range map[string]string{
		"http://x/\x1b[A\x1b[B\n":   "http://x/",
		"3\x1bOA":                   "3",
		"\x1b[1;5C25\x04\x1a":       "25",
		"a\tb":                      "a b",
		"https://example.com/héllo": "https://example.com/héllo",
	} {
		if got := cleanAnswer(in); got != want {
			t.Errorf("cleanAnswer(%q) = %q, want %q", in, got, want)
		}
	}
}

// TERM=dumb cannot redraw and often cannot report its size, but it is still
// a terminal a person reads: text is laid out for 80 columns, without
// escapes, instead of being broken at the edge by the terminal.
func TestDumbTerminalWrapsAt80(t *testing.T) {
	a, out, _, _ := testApp(t)
	a.isTTY = func(io.Writer) bool { return true }
	a.getenv = func(k string) string {
		if k == "TERM" {
			return "dumb"
		}
		return ""
	}
	if got := a.lineWidth(out); got != 79 {
		t.Fatalf("lineWidth on TERM=dumb = %d, want 79", got)
	}
	if caps := a.termCaps(out); caps.TTY {
		t.Fatalf("TERM=dumb must not redraw: %+v", caps)
	}
	a.Main([]string{"help", "run"})
	s := out.String()
	if strings.ContainsAny(s, "\x1b\r") {
		t.Fatalf("escape or \\r on TERM=dumb")
	}
	for _, l := range strings.Split(s, "\n") {
		if tui.VisibleWidth(l) > 79 && !isCommand(l) {
			t.Errorf("line wider than 79 on TERM=dumb: %q", l)
		}
	}
	a.isTTY = func(io.Writer) bool { return false }
	if got := a.lineWidth(out); got != 0 {
		t.Errorf("lineWidth on a dumb pipe = %d, want 0", got)
	}
}
