package loadtest

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// A live rate change keeps every slot due before it where it was and puts
// the slots after it on the new rate, with at() and countBefore() agreeing.
func TestScheduleWithRateIsContinuous(t *testing.T) {
	sec := func(f float64) time.Duration { return time.Duration(f * float64(time.Second)) }
	cases := []struct {
		name  string
		base  rateSchedule
		at    time.Duration
		rate  float64
		later []struct {
			at   time.Duration
			rate float64
		}
	}{
		{name: "raise", base: newRateSchedule(100, 0), at: sec(1.25), rate: 400},
		{name: "lower", base: newRateSchedule(100, 0), at: sec(2), rate: 10},
		{name: "during ramp", base: newRateSchedule(100, 4*time.Second), at: sec(1.5), rate: 50},
		{name: "pause then resume", base: newRateSchedule(100, 0), at: sec(1.005), rate: 0, later: []struct {
			at   time.Duration
			rate float64
		}{{sec(3), 100}}},
		{name: "two changes", base: newRateSchedule(100, 0), at: sec(1), rate: 1000, later: []struct {
			at   time.Duration
			rate float64
		}{{sec(1.5), 7}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.base.withRate(tc.at, tc.rate)
			for _, l := range tc.later {
				s = s.withRate(l.at, l.rate)
			}
			before := tc.base.countBefore(tc.at)
			if got := s.countBefore(tc.at); got != before {
				t.Fatalf("countBefore(change) = %d, the old schedule had %d", got, before)
			}
			for k := int64(0); k < before; k++ {
				if s.at(k) != tc.base.at(k) {
					t.Fatalf("slot %d moved from %v to %v", k, tc.base.at(k), s.at(k))
				}
			}
			// at and countBefore agree everywhere after the change.
			for k := before; k < before+300; k++ {
				due := s.at(k)
				if due == math.MaxInt64 {
					continue
				}
				if due < tc.at {
					t.Fatalf("slot %d due %v, before the change at %v", k, due, tc.at)
				}
				if n := s.countBefore(due); n != k {
					t.Fatalf("countBefore(at(%d)=%v) = %d", k, due, n)
				}
				if n := s.countBefore(due + 1); n != k+1 && s.at(k+1) != due {
					t.Fatalf("countBefore just after slot %d = %d", k, n)
				}
			}
		})
	}
}

func TestScheduleRateAfterChange(t *testing.T) {
	s := newRateSchedule(100, 0).withRate(time.Second, 400)
	// 100 slots in the first second, then 400/s: 300 slots in the next 0.75 s.
	if n := s.countBefore(1750 * time.Millisecond); n != 400 {
		t.Fatalf("countBefore(1.75s) = %d, want 400", n)
	}
	p := s.withRate(2*time.Second, 0)
	if n := p.countBefore(10 * time.Second); n != 500 {
		t.Fatalf("paused at 2 s: %d slots due by 10 s, want 500", n)
	}
	if d := p.at(500); d != math.MaxInt64 {
		t.Fatalf("slot 500 due %v while paused", d)
	}
	r := p.withRate(5*time.Second, 10)
	if d := r.at(500); d != 5*time.Second {
		t.Fatalf("first slot after resume due %v, want 5s", d)
	}
	if v, ok := r.rateAt(6 * time.Second); !ok || v != 10 {
		t.Fatalf("rateAt = %v %v", v, ok)
	}
	if _, ok := newRateSchedule(100, 0).rateAt(time.Second); ok {
		t.Fatal("rateAt without changes must say none")
	}
}

func controlEngine(t *testing.T, cfg models.TestConfig) *Engine {
	t.Helper()
	e := NewEngine("t", cfg, testLimits())
	e.EnableControls()
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	return e
}

func TestControlRateChangeSegments(t *testing.T) {
	srv := okServer(t)
	e := controlEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 5, RequestsPerSecond: 100, Workers: 20, TimeoutSeconds: 5})
	time.Sleep(1500 * time.Millisecond)
	st, err := e.Control(ControlRate, 300, "test")
	if err != nil {
		t.Fatal(err)
	}
	if st.Rate != 300 || st.State != ControlRunning || st.Segment != 1 || !st.OpenModel {
		t.Fatalf("state %+v", st)
	}
	waitDone(t, e, 15*time.Second)
	fr := e.FinalResult()
	if len(fr.Controls) != 1 || fr.Controls[0].Rate != 300 || fr.Controls[0].Source != "test" {
		t.Fatalf("controls %+v", fr.Controls)
	}
	at := fr.Controls[0].AtSec
	if len(fr.Segments) != 2 {
		t.Fatalf("segments %+v", fr.Segments)
	}
	a, b := fr.Segments[0], fr.Segments[1]
	w := int(at)
	if a.FromSec != 0 || a.ToSec != w || b.FromSec != w+1 || b.ToSec != 5 {
		t.Fatalf("segments must skip the transition window %d: %+v %+v", w, a, b)
	}
	if a.Label != "rate 100/s" || b.Label != "rate 300/s" {
		t.Fatalf("labels %q %q", a.Label, b.Label)
	}
	// Each segment counts whole windows at its own rate (a loaded box may
	// drop a few slots: they are reported, so sent + dropped is exact).
	if got := a.Requests + a.Dropped; got != int64(100*a.Windows) {
		t.Fatalf("segment 0: %d sent+dropped in %d windows", got, a.Windows)
	}
	if got := b.Requests + b.Dropped; got != int64(300*b.Windows) {
		t.Fatalf("segment 1: %d sent+dropped in %d windows", got, b.Windows)
	}
	if a.Latency == nil || b.Latency == nil || b.Latency.Count != b.Requests {
		t.Fatalf("segment latency %+v %+v", a.Latency, b.Latency)
	}
	// The whole run still accounts for every slot of the live schedule.
	want := 100*at + 300*(5-at)
	if got := float64(fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations); math.Abs(got-want) > 2 {
		t.Fatalf("sent+dropped %v, live schedule had %v", got, want)
	}
	if math.Abs(fr.TargetRPS-want/5) > 1 {
		t.Fatalf("target rps %v, want the schedule's average %v", fr.TargetRPS, want/5)
	}
}

func TestControlPauseResume(t *testing.T) {
	srv := okServer(t)
	e := controlEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 5, RequestsPerSecond: 200, Workers: 10, TimeoutSeconds: 5})
	time.Sleep(1200 * time.Millisecond)
	if st, err := e.Control(ControlPause, 0, "test"); err != nil || st.State != ControlPaused || st.Rate != 200 {
		t.Fatalf("pause: %+v %v", st, err)
	}
	time.Sleep(2 * time.Second)
	if st, err := e.Control(ControlResume, 0, "test"); err != nil || st.State != ControlRunning {
		t.Fatalf("resume: %+v %v", st, err)
	}
	waitDone(t, e, 15*time.Second)
	fr := e.FinalResult()
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %s", fr.Test.Status)
	}
	if len(fr.Segments) != 3 || fr.Segments[1].Label != "paused" {
		t.Fatalf("segments %+v", fr.Segments)
	}
	if p := fr.Segments[1]; p.Requests != 0 || p.Windows < 1 {
		t.Fatalf("paused segment sent %d in %d windows", p.Requests, p.Windows)
	}
	if r := fr.Segments[2]; r.Windows < 1 || r.Requests+r.Dropped != int64(200*r.Windows) {
		t.Fatalf("resumed segment %+v: senders must come back after a pause", r)
	}
	pause, resume := fr.Controls[0].AtSec, fr.Controls[1].AtSec
	want := 200 * (5 - (resume - pause))
	if got := float64(fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations); math.Abs(got-want) > 2 {
		t.Fatalf("sent+dropped %v, want %v", got, want)
	}
}

// Raising the rate past what max-in-flight can carry must show up as queueing
// and dropped iterations, never as slots silently skipped.
func TestControlRaiseBeyondCapacityIsHonest(t *testing.T) {
	srv := slowServer(t, 50*time.Millisecond)
	e := controlEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 3, RequestsPerSecond: 20, MaxInFlight: 4, Workers: 4, TimeoutSeconds: 5})
	time.Sleep(1100 * time.Millisecond)
	if _, err := e.Control(ControlRate, 400, "test"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 15*time.Second)
	fr := e.FinalResult()
	at := fr.Controls[0].AtSec
	want := 20*at + 400*(3-at)
	sent, dropped := fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations
	if math.Abs(float64(sent+dropped)-want) > 2 {
		t.Fatalf("sent %d + dropped %d, schedule had %v", sent, dropped, want)
	}
	// 4 senders x 50 ms can carry ~80/s, so most of the 400/s is dropped.
	if dropped < int64(want/3) {
		t.Fatalf("dropped %d of %v: the backlog must be reported", dropped, want)
	}
}

func TestControlClosedWorkers(t *testing.T) {
	srv := slowServer(t, 10*time.Millisecond)
	e := controlEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 4, Workers: 8, TimeoutSeconds: 5})
	time.Sleep(1100 * time.Millisecond)
	if _, err := e.Control(ControlRate, 10, "test"); !errors.Is(err, ErrControlNotOpen) {
		t.Fatalf("rate on a closed run: %v", err)
	}
	if _, err := e.Control(ControlWorkers, 9, "test"); !errors.Is(err, ErrControlBadValue) {
		t.Fatalf("workers above -c: %v", err)
	}
	st, err := e.Control(ControlWorkers, 2, "test")
	if err != nil || st.Workers != 2 || st.MaxWorkers != 8 {
		t.Fatalf("workers: %+v %v", st, err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := e.activeWorkers.Load(); n != 2 {
		t.Fatalf("%d workers active, want 2", n)
	}
	waitDone(t, e, 15*time.Second)
	fr := e.FinalResult()
	if len(fr.Segments) != 2 || fr.Segments[0].Label != "workers 8" || fr.Segments[1].Label != "workers 2" {
		t.Fatalf("segments %+v", fr.Segments)
	}
	// ~10 ms per request: 8 workers do more than 2 (about 4x on a quiet
	// machine; Windows timers and a loaded box narrow the gap).
	if a, b := fr.Segments[0].Throughput, fr.Segments[1].Throughput; a <= 1.2*b {
		t.Fatalf("throughput 8 workers %v vs 2 workers %v", a, b)
	}
}

func TestControlRefusedAndFinished(t *testing.T) {
	srv := okServer(t)
	cases := []struct {
		name string
		cfg  models.TestConfig
		prep func(*Engine)
	}{
		{"stages", models.TestConfig{URL: srv.URL, DurationSeconds: 1, RequestsPerSecond: 10, Workers: 2, TimeoutSeconds: 5, Stages: []models.Stage{{DurationSeconds: 1, Rate: 10}}}, nil},
		{"count", models.TestConfig{URL: srv.URL, DurationSeconds: 1, RequestsPerSecond: 10, Workers: 2, TimeoutSeconds: 5}, func(e *Engine) { e.SetMaxRequests(5) }},
		{"agent share", models.TestConfig{URL: srv.URL, DurationSeconds: 1, RequestsPerSecond: 10, Workers: 2, TimeoutSeconds: 5}, func(e *Engine) { e.SetShare(0, 2) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEngine("t", tc.cfg, testLimits())
			e.EnableControls()
			if tc.prep != nil {
				tc.prep(e)
			}
			if err := e.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			_, err := e.Control(ControlPause, 0, "test")
			if !errors.Is(err, ErrControlUnavailable) {
				t.Fatalf("err %v", err)
			}
			waitDone(t, e, 10*time.Second)
		})
	}
	// Not enabled: unavailable. Finished: finished.
	e := NewEngine("t", models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5}, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Control(ControlPause, 0, "test"); !errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("not enabled: %v", err)
	}
	waitDone(t, e, 10*time.Second)
	e2 := controlEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5})
	waitDone(t, e2, 10*time.Second)
	if _, err := e2.Control(ControlPause, 0, "test"); !errors.Is(err, ErrControlFinished) {
		t.Fatalf("finished: %v", err)
	}
	if fr := e2.FinalResult(); fr.Controls != nil || fr.Segments != nil {
		t.Fatalf("a run never changed has no controls or segments: %+v %+v", fr.Controls, fr.Segments)
	}
}

func TestControlStopKeepsReport(t *testing.T) {
	srv := okServer(t)
	e := controlEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 10, RequestsPerSecond: 50, Workers: 4, TimeoutSeconds: 5})
	time.Sleep(1200 * time.Millisecond)
	st, err := e.Control(ControlStop, 0, "test")
	if err != nil || st.State != ControlStopping {
		t.Fatalf("stop: %+v %v", st, err)
	}
	waitDone(t, e, 10*time.Second)
	fr := e.FinalResult()
	if fr.Test.Status != models.StatusCancelled || fr.Metrics.TotalRequests == 0 {
		t.Fatalf("status %s, %d requests", fr.Test.Status, fr.Metrics.TotalRequests)
	}
	if len(fr.Controls) != 1 || fr.Controls[0].Action != ControlStop || fr.Segments != nil {
		t.Fatalf("a stop is recorded but does not split the run: %+v %+v", fr.Controls, fr.Segments)
	}
}

// The transition window is left out of both segments; two changes inside
// one window are one transition; a segment between changes two seconds
// apart has no whole window.
func TestSegmentsFromWindows(t *testing.T) {
	iv := func(n int) []models.IntervalStat {
		out := make([]models.IntervalStat, n)
		for i := range out {
			out[i] = models.IntervalStat{T: float64(i + 1), Requests: int64(10 * (i + 1)), Failed: int64(i % 2)}
		}
		return out
	}
	cfg := models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, Workers: 5}
	segs := segments(cfg, []models.ControlEvent{
		{AtSec: 2.4, Action: ControlRate, Rate: 200},
		{AtSec: 2.9, Action: ControlRate, Rate: 300},
		{AtSec: 4.1, Action: ControlPause},
		{AtSec: 7.5, Action: ControlStop},
	}, iv(8), nil)
	type want struct {
		from, to, windows int
		label             string
		requests          int64
	}
	exp := []want{
		{0, 2, 2, "rate 100/s", 10 + 20},
		{3, 4, 1, "rate 300/s", 40},
		{5, 8, 3, "paused", 60 + 70 + 80},
	}
	if len(segs) != len(exp) {
		t.Fatalf("segments %+v", segs)
	}
	for i, w := range exp {
		s := segs[i]
		if s.Index != i || s.FromSec != w.from || s.ToSec != w.to || s.Windows != w.windows || s.Label != w.label || s.Requests != w.requests {
			t.Errorf("segment %d = %+v, want %+v", i, s, w)
		}
		if s.Latency != nil {
			t.Errorf("no window histograms: segment %d must have no latency", i)
		}
	}
	if segs[0].Throughput != 15 || segs[0].ErrorRate != roundTo(1.0/30*100, 3) {
		t.Errorf("throughput %v error rate %v", segs[0].Throughput, segs[0].ErrorRate)
	}
	// Changes one second apart leave a segment with no whole window.
	segs = segments(cfg, []models.ControlEvent{{AtSec: 1.5, Action: ControlRate, Rate: 2}, {AtSec: 2.5, Action: ControlRate, Rate: 3}}, iv(4), nil)
	if len(segs) != 3 || segs[1].Windows != 0 || segs[1].Label != "rate 2/s" || segs[2].FromSec != 3 {
		t.Fatalf("segments %+v", segs)
	}
	// A rate set while paused is an event at that time, but the load only
	// changes at the resume: one paused segment, then the new rate.
	segs = segments(cfg, []models.ControlEvent{
		{AtSec: 1.2, Action: ControlPause},
		{AtSec: 3.4, Action: ControlRate, Rate: 250},
		{AtSec: 5.6, Action: ControlResume, Rate: 250},
	}, iv(8), nil)
	if len(segs) != 3 || segs[1].Label != "paused" || segs[1].FromSec != 2 || segs[1].ToSec != 5 || segs[2].Label != "rate 250/s" || segs[2].FromSec != 6 {
		t.Fatalf("rate while paused: segments %+v", segs)
	}
	if segments(cfg, []models.ControlEvent{{AtSec: 1, Action: ControlStop}}, iv(3), nil) != nil {
		t.Fatal("a stop alone makes no segments")
	}
}

// A rate (or workers) set while paused is recorded when it is set, not only
// at the resume: the report says when the user chose it.
func TestControlRateWhilePausedIsRecorded(t *testing.T) {
	srv := okServer(t)
	e := controlEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 4, RequestsPerSecond: 100, Workers: 10, TimeoutSeconds: 5})
	time.Sleep(1200 * time.Millisecond)
	if _, err := e.Control(ControlPause, 0, "test"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	st, err := e.Control(ControlRate, 150, "test")
	if err != nil || st.State != ControlPaused || st.Rate != 150 {
		t.Fatalf("rate while paused: %+v %v", st, err)
	}
	if ev := e.controlEvents(); len(ev) != 2 || ev[1].Action != ControlRate || ev[1].Rate != 150 {
		t.Fatalf("events before resume: %+v (the rate change must be recorded when it is set)", ev)
	}
	time.Sleep(time.Second)
	if _, err := e.Control(ControlResume, 0, "test"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 15*time.Second)
	fr := e.FinalResult()
	if len(fr.Controls) != 3 || fr.Controls[2].Action != ControlResume || fr.Controls[2].Rate != 150 {
		t.Fatalf("controls %+v", fr.Controls)
	}
	for _, s := range fr.Segments {
		if s.Label == "paused" && s.Requests != 0 {
			t.Fatalf("paused segment sent %d: %+v", s.Requests, fr.Segments)
		}
	}
	if last := fr.Segments[len(fr.Segments)-1]; last.Label != "rate 150/s" {
		t.Fatalf("segments %+v", fr.Segments)
	}
}

// Closed loop: workers set while paused are recorded at once too.
func TestControlWorkersWhilePausedIsRecorded(t *testing.T) {
	srv := okServer(t)
	e := controlEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 3, Workers: 4, TimeoutSeconds: 5})
	time.Sleep(1200 * time.Millisecond)
	if _, err := e.Control(ControlPause, 0, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Control(ControlWorkers, 2, "test"); err != nil {
		t.Fatal(err)
	}
	if ev := e.controlEvents(); len(ev) != 2 || ev[1].Action != ControlWorkers || ev[1].Workers != 2 {
		t.Fatalf("events: %+v", ev)
	}
	if got := e.workerCap.Load(); got != 0 {
		t.Fatalf("worker cap %d while paused, want 0", got)
	}
	if _, err := e.Control(ControlResume, 0, "test"); err != nil {
		t.Fatal(err)
	}
	if got := e.workerCap.Load(); got != 2 {
		t.Fatalf("worker cap %d after resume, want 2", got)
	}
	waitDone(t, e, 15*time.Second)
}

func slowServer(t *testing.T, d time.Duration) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sleepCtx(r, d)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A run paused until its end finishes on time, closed loop and open alike:
// parked senders and workers leave when the measured window ends.
func TestControlPausedUntilTheEnd(t *testing.T) {
	srv := okServer(t)
	for _, cfg := range []models.TestConfig{
		{URL: srv.URL, DurationSeconds: 3, RequestsPerSecond: 100, Workers: 4, TimeoutSeconds: 5},
		{URL: srv.URL, DurationSeconds: 3, Workers: 4, TimeoutSeconds: 5},
	} {
		e := controlEngine(t, cfg)
		time.Sleep(1100 * time.Millisecond)
		if _, err := e.Control(ControlPause, 0, "test"); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		waitDone(t, e, 10*time.Second)
		if d := time.Since(start); d > 4*time.Second {
			t.Fatalf("finished %v after the pause, want about 2 s", d)
		}
		fr := e.FinalResult()
		if fr.Test.Status != models.StatusCompleted {
			t.Fatalf("status %s", fr.Test.Status)
		}
		last := fr.Segments[len(fr.Segments)-1]
		if !last.Paused || last.Requests != 0 {
			t.Fatalf("last segment %+v", last)
		}
	}
}
