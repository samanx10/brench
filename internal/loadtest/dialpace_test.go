package loadtest

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// stallingListener does not call Accept until open is closed, like a target
// whose accept loop is starved, and counts the connections it accepted.
type stallingListener struct {
	net.Listener
	open     chan struct{}
	accepted atomic.Int64
}

func (l *stallingListener) Accept() (net.Conn, error) {
	<-l.open
	c, err := l.Listener.Accept()
	if err == nil {
		l.accepted.Add(1)
	}
	return c, err
}

// acceptStallRun runs 1000 req/s for 1 s against a server that accepts
// nothing for the first stall, and returns the run and the connections the
// server accepted.
func acceptStallRun(t *testing.T, stall time.Duration, dialRate int) (models.FinalResult, int64, time.Duration) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sl := &stallingListener{Listener: ln, open: make(chan struct{})}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Listener = sl
	srv.Start()
	defer srv.Close()
	time.AfterFunc(stall, func() { close(sl.open) })
	e := NewEngine("dials", models.TestConfig{URL: srv.URL, DurationSeconds: 1, RequestsPerSecond: 1000, MaxInFlight: 1000, TimeoutSeconds: 5}, testLimits())
	e.SetDialRate(dialRate)
	start := time.Now()
	if err := e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 15*time.Second)
	return e.FinalResult(), sl.accepted.Load(), time.Since(start)
}

// TestDialPacingBoundsTheStorm: a target that stops accepting for 300 ms
// while 1000 req/s arrive makes every queued slot open a connection. The
// pacer caps how many: the burst plus the rate over the run, whatever the
// machine's load (a starved generator only dials less). Unpaced, the storm
// overflows the accept queue: on Windows (200 queued) that is "connection
// refused" (Linux and macOS retry the SYN instead).
func TestDialPacingBoundsTheStorm(t *testing.T) {
	const stall = 300 * time.Millisecond
	fr, accepted, took := acceptStallRun(t, stall, DefaultDialRate) // the Windows default, on every OS
	// A token bucket never hands out more than burst + rate x elapsed.
	if limit := int64(DefaultDialBurst) + int64(float64(DefaultDialRate)*took.Seconds()) + 1; accepted > limit {
		t.Fatalf("paced run opened %d connections, more than burst %d + %d/s", accepted, DefaultDialBurst, DefaultDialRate)
	}
	paced := fr.Errors["connection refused"]
	ufr, uaccepted, _ := acceptStallRun(t, stall, -1)
	unpaced := ufr.Errors["connection refused"]
	t.Logf("accept stalled %v at 1000 req/s: paced %d connections, %d refused, service p99 %.0f ms; unpaced %d connections, %d refused",
		stall, accepted, paced, fr.ServiceTime.P99, uaccepted, unpaced)
	// Both runs account for every slot.
	for _, r := range []models.FinalResult{fr, ufr} {
		if r.Metrics.TotalRequests+r.Metrics.DroppedIterations != 1000 {
			t.Fatalf("sent %d + dropped %d of 1000", r.Metrics.TotalRequests, r.Metrics.DroppedIterations)
		}
	}
	// Refusal counts are logged, not asserted: when the whole machine is
	// starved the server's accept loop can stay stopped for seconds after the
	// stall ends, and then any arrival rate overflows the queue.
}

// TestDialRateFromConfig: TestConfig.MaxDialsPerSec sets the pacing when
// SetDialRate is not called (serve, vs, the interleaved gate and agents only
// pass a config), and the token-bucket bound holds for it.
func TestDialRateFromConfig(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sl := &stallingListener{Listener: ln, open: make(chan struct{})}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Listener = sl
	srv.Start()
	defer srv.Close()
	time.AfterFunc(300*time.Millisecond, func() { close(sl.open) })
	const dials = 20
	e := NewEngine("dials-cfg", models.TestConfig{URL: srv.URL, DurationSeconds: 1, RequestsPerSecond: 1000, MaxInFlight: 1000, TimeoutSeconds: 5, MaxDialsPerSec: dials}, testLimits())
	start := time.Now()
	if err := e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 15*time.Second)
	took := time.Since(start)
	if limit := int64(min(DefaultDialBurst, dials)) + int64(dials*took.Seconds()) + 1; sl.accepted.Load() > limit {
		t.Fatalf("config pacing %d/s opened %d connections in %v, more than %d", dials, sl.accepted.Load(), took, limit)
	}
	fr := e.FinalResult()
	if fr.Metrics.TotalRequests+fr.Metrics.DroppedIterations != 1000 {
		t.Fatalf("sent %d + dropped %d of 1000", fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations)
	}
	if got := e.Config().MaxDialsPerSec; got != dials {
		t.Fatalf("engine config maxDialsPerSec = %d, want %d", got, dials)
	}
}

func TestValidateMaxDialsPerSec(t *testing.T) {
	for v, ok := range map[int]bool{-2: false, -1: true, 0: true, 100: true} {
		err := ValidateConfig(models.TestConfig{URL: "http://127.0.0.1:1/", Method: "GET", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 1, MaxDialsPerSec: v}, testLimits())
		if (err == nil) != ok {
			t.Errorf("maxDialsPerSec %d: err %v", v, err)
		}
	}
}

// The default pacing is for Windows listeners (200 queued, the rest
// refused); Linux and macOS run unpaced unless asked (docs/performance.md).
func TestDefaultDialPacingIsWindowsOnly(t *testing.T) {
	for goos, want := range map[string]bool{"windows": true, "linux": false, "darwin": false, "freebsd": false} {
		if got := defaultDialPacing(goos); got != want {
			t.Errorf("defaultDialPacing(%q) = %v, want %v", goos, got, want)
		}
	}
}
