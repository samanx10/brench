package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

func TestKeyParser(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"+", []string{keyFaster}},
		{"=-_", []string{keyFaster, keySlower, keySlower}},
		{" pP", []string{keyPause, keyPause, keyPause}},
		{"qQ", []string{keyStop, keyStop}},
		{"?h", []string{keyHelp, keyHelp}},
		{"\x1b[A\x1b[B", []string{keyFaster, keySlower}},
		{"\x1bOA", []string{keyFaster}},           // application cursor keys
		{"\x1b[C\x1b[1;5D+", []string{keyFaster}}, // left/right and a modified arrow are ignored
		{"xyz\r\n", nil},
	}
	for _, tc := range cases {
		var p keyParser
		var got []string
		for _, b := range []byte(tc.in) {
			if a := p.feed(b); a != "" {
				got = append(got, a)
			}
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%q: %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestReadKeys(t *testing.T) {
	ch := make(chan string, 8)
	readKeys(bytes.NewReader([]byte("+ q")), ch)
	close(ch)
	var got []string
	for a := range ch {
		got = append(got, a)
	}
	if strings.Join(got, ",") != "faster,pause,stop" {
		t.Fatalf("%v", got)
	}
}

func TestStepLoad(t *testing.T) {
	cases := []struct {
		v      int
		up     bool
		hi     int
		expect int
	}{
		{1000, true, 0, 1100},
		{1000, false, 0, 900},
		{5, true, 0, 6}, // at least one
		{5, false, 0, 4},
		{1, false, 0, 1}, // floor
		{8, true, 8, 8},  // the run's workers cap it
		{7, true, 8, 8},
	}
	for _, c := range cases {
		if got := stepLoad(c.v, c.up, 1, c.hi); got != c.expect {
			t.Errorf("stepLoad(%d, %v, hi %d) = %d, want %d", c.v, c.up, c.hi, got, c.expect)
		}
	}
}

// fakeControl records the calls applyKey makes.
type fakeControl struct {
	st    loadtest.ControlState
	calls []string
	err   error
}

func (f *fakeControl) ControlState() (loadtest.ControlState, error) { return f.st, f.err }
func (f *fakeControl) Control(action string, value int, source string) (loadtest.ControlState, error) {
	f.calls = append(f.calls, action+":"+itoa(value)+":"+source)
	switch action {
	case loadtest.ControlRate:
		f.st.Rate = value
	case loadtest.ControlWorkers:
		f.st.Workers = value
	case loadtest.ControlPause:
		f.st.State = loadtest.ControlPaused
	case loadtest.ControlResume:
		f.st.State = loadtest.ControlRunning
	}
	return f.st, nil
}

func itoa(n int) string { return fmtInt(int64(n)) }

func TestApplyKey(t *testing.T) {
	open := &fakeControl{st: loadtest.ControlState{State: loadtest.ControlRunning, Rate: 1000, OpenModel: true}}
	if n := applyKey(open, keyFaster); !strings.Contains(n, "rate 1100/s from now on") {
		t.Fatalf("note %q", n)
	}
	applyKey(open, keySlower)
	applyKey(open, keyPause)
	if n := applyKey(open, keyPause); !strings.Contains(n, "from now on") {
		t.Fatalf("resume note %q", n)
	}
	if got := strings.Join(open.calls, " "); got != "rate:1,100:keys rate:990:keys pause:0:keys resume:0:keys" {
		t.Fatalf("calls %s", got)
	}

	min := &fakeControl{st: loadtest.ControlState{State: loadtest.ControlRunning, Rate: 1, OpenModel: true}}
	if n := applyKey(min, keySlower); !strings.Contains(n, "minimum") || len(min.calls) != 0 {
		t.Fatalf("at 1/s: %q %v", n, min.calls)
	}

	closed := &fakeControl{st: loadtest.ControlState{State: loadtest.ControlRunning, Workers: 8, MaxWorkers: 8}}
	if n := applyKey(closed, keyFaster); !strings.Contains(n, "-c") || len(closed.calls) != 0 {
		t.Fatalf("at -c: %q", n)
	}
	if n := applyKey(closed, keySlower); !strings.Contains(n, "workers 7 of 8") {
		t.Fatalf("note %q", n)
	}

	warm := &fakeControl{err: loadtest.ErrControlWarmup}
	if n := applyKey(warm, keyFaster); !strings.Contains(n, "warming up") {
		t.Fatalf("warmup %q", n)
	}
	if n := keyError(errors.New("x")); n != "x" {
		t.Fatal(n)
	}
}

func TestKeysLine(t *testing.T) {
	if l := keysLine(loadtest.ControlState{State: loadtest.ControlRunning, Rate: 500, OpenModel: true}); l != "keys  +/- rate 500/s · space pause · q stop · ? help" {
		t.Fatalf("%q", l)
	}
	if l := keysLine(loadtest.ControlState{State: loadtest.ControlPaused, Workers: 3, MaxWorkers: 10}); !strings.Contains(l, "+/- workers 3 of 10 · space resume") {
		t.Fatalf("%q", l)
	}
}

// The terminal is put back exactly once, however many ways out call close.
func TestKeyInputRestoresOnce(t *testing.T) {
	n := 0
	k := &keyInput{restore: func() { n++ }}
	k.close()
	k.close()
	var nilKeys *keyInput
	nilKeys.close()
	if n != 1 || nilKeys.ch() != nil {
		t.Fatalf("restored %d times", n)
	}
}

// Keys are read only from a terminal on stdin: a pipe or a test reader never.
func TestKeysWantedNeedsTerminalStdin(t *testing.T) {
	a, _, _, _ := testApp(t)
	a.stdin = strings.NewReader("+")
	if a.keysWanted(runOptions{live: true}) {
		t.Fatal("keys from a non-terminal stdin")
	}
}

func TestReportLoadChanges(t *testing.T) {
	r := models.FinalResult{
		Test:    models.Test{Status: models.StatusCancelled, Config: models.TestConfig{URL: "http://x/", Executor: models.ExecutorConstantRate, RequestsPerSecond: 100}},
		Metrics: models.MetricsSnapshot{TotalRequests: 600},
		Controls: []models.ControlEvent{
			{AtSec: 2.4, Action: "rate", Rate: 300, Source: "keys"},
			{AtSec: 4.5, Action: "stop", Source: "keys"},
		},
		Segments: []models.LoadSegment{
			{FromSec: 0, ToSec: 2, Label: "rate 100/s", Windows: 2, Requests: 200, Throughput: 100, Latency: &models.LatencyStats{P50: 1, P95: 2, P99: 3}},
			{Index: 1, FromSec: 3, ToSec: 4, Label: "rate 300/s", Windows: 1, Requests: 300, Throughput: 300, Failed: 3, ErrorRate: 1, Dropped: 5, Latency: &models.LatencyStats{P50: 4, P95: 5, P99: 6}},
		},
	}
	var b bytes.Buffer
	RenderReport(&b, r, ReportOptions{})
	out := b.String()
	for _, want := range []string{"Load changes", "changed 1 time while", "0-2", "rate 100/s", "rate 300/s", "5 arrivals dropped", "stopped early (q)", "rate changed live from 100"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	var md bytes.Buffer
	if err := WriteMarkdown(&md, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md.String(), "**Load changed 1 time during the run**") || !strings.Contains(md.String(), "| 3-4 | rate 300/s |") {
		t.Errorf("markdown:\n%s", md.String())
	}
}
