package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/tui"
)

func TestReflow(t *testing.T) {
	in := strings.Join([]string{
		"  Requests  1,000 in 5 s  ·  200.0 req/s",
		"    p99         184 ms   99 in 100 were faster: the slow end people notice",
		"    Service time p99 (send to response) = 183 ms. Measured from when each",
		"    request was due, people waited p99 = 184 ms.",
		"    0.384 ms of that p99 was waiting in line.",
		"  brench quickstart                         a 5-second demo on a built-in server, explained",
		"  Verdict   p99 is 183 ms because the target stalled: service time p99 is 835x",
		"            its p50 (0.219 ms)",
		"    brench \"http://127.0.0.1:60144/stall?every=2&for=200\" --rate 200 -d 5 --allow-private",
	}, "\n")
	got := reflow(in, 59)
	want := strings.Join([]string{
		"  Requests  1,000 in 5 s  ·  200.0 req/s",
		"    p99         184 ms   99 in 100 were faster: the slow",
		"                         end people notice",
		"    Service time p99 (send to response) = 183 ms. Measured",
		"    from when each request was due, people waited p99 =",
		"    184 ms.",
		"    0.384 ms of that p99 was waiting in line.",
		"  brench quickstart",
		"      a 5-second demo on a built-in server, explained",
		"  Verdict   p99 is 183 ms because the target stalled:",
		"            service time p99 is 835x its p50 (0.219 ms)",
		"    brench \"http://127.0.0.1:60144/stall?every=2&for=200\" --rate 200 -d 5 --allow-private",
	}, "\n")
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if reflow(in, 0) != in || reflow(in, 200) != in {
		t.Error("a wide or unknown terminal changed the text")
	}
}

// Colour escapes do not count as width and survive the wrap.
func TestReflowKeepsColour(t *testing.T) {
	red, reset := "\x1b[31m", "\x1b[0m"
	in := "    ! " + red + "The target stalled: service time p99 is 893x its p50" + reset + " (183 ms vs 0.205 ms)"
	got := reflow(in, 40)
	for _, l := range strings.Split(got, "\n") {
		if w := tui.VisibleWidth(l); w > 40 {
			t.Errorf("%d columns: %q", w, l)
		}
	}
	if tui.StripANSI(strings.Join(strings.Fields(got), " ")) != tui.StripANSI(strings.Join(strings.Fields(in), " ")) {
		t.Errorf("words changed:\n%q\n%q", got, in)
	}
	if !strings.Contains(got, red) || !strings.Contains(got, reset) {
		t.Errorf("escapes lost: %q", got)
	}
}

// Plain brench fits an 80-column terminal as written, and at 60 columns the
// reflow keeps every line inside the screen.
func TestStartScreenFits(t *testing.T) {
	for _, l := range strings.Split(firstRunHelp, "\n") {
		if w := tui.VisibleWidth(l); w > 79 {
			t.Errorf("%d columns: %q", w, l)
		}
	}
	for _, l := range strings.Split(reflow(firstRunHelp, 59), "\n") {
		if w := tui.VisibleWidth(l); w > 59 {
			t.Errorf("at 60 columns, %d: %q", w, l)
		}
	}
}

// A URL or path longer than a continuation line goes on a line of its own,
// moved left to fit when that is enough, and is never split: a copied URL
// must be the whole URL.
func TestReflowLongTokenOwnLine(t *testing.T) {
	url := "https://api.example.com/v1/orders/2026/12/26/search?status=open&page=1" // 70 columns
	cases := []struct {
		in    string
		width int
		want  []string
	}{
		{"    The target " + url + " answered 503 to every request.", 60, []string{
			"    The target",
			url,
			"    answered 503 to every request.",
		}},
		{"  Target    " + url + " (from the config)", 74, []string{
			"  Target",
			"    " + url, // moved left from column 12 to fit 74
			"            (from the config)",
		}},
		{"    Wrote the report to C:/Users/someone/Documents/benchmarks/2026-12-26/run.html and the JSON next to it.", 50, []string{
			"    Wrote the report to",
			"C:/Users/someone/Documents/benchmarks/2026-12-26/run.html",
			"    and the JSON next to it.",
		}},
	}
	for _, c := range cases {
		got := strings.Split(reflow(c.in, c.width), "\n")
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("width %d:\ngot\n%s\nwant\n%s", c.width, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
}

func TestMsgWrapperLongTokenOwnLine(t *testing.T) {
	var b bytes.Buffer
	m := &msgWrapper{w: &b, width: func() int { return 59 }}
	path := "C:/Users/someone/Documents/benchmarks/configs/checkout-flow.yaml" // 64 columns
	m.Write([]byte("brench: cannot read " + path + ": the system cannot find the file specified\n"))
	want := "brench: cannot read\n" + path + ":\n  the system cannot find the file specified\n"
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
}

// Report prose (wrapText) and reflowed text never leave a unit at the
// start of a line, away from its number: "(0.886" / "ms)" read as two facts.
func TestWrapKeepsNumberWithUnit(t *testing.T) {
	s := "Service p99 is 5x its p50 (0.886 ms); throughput 1,234 req/s, 12 iterations/s and 3.1 MiB."
	for n := 12; n <= 40; n++ {
		for _, l := range wrapText(s, n) {
			for _, u := range []string{"ms)", "req/s,", "iterations/s", "MiB."} {
				if strings.HasPrefix(l, u) {
					t.Fatalf("width %d: line starts with its unit: %q", n, l)
				}
			}
		}
	}
}
