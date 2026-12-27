package loadtest

import (
	"encoding/json"
	"testing"
	"time"
)

func TestTailIndexBounds(t *testing.T) {
	prev := -1
	for _, d := range []time.Duration{0, 1, 7, 8, 9, 15, 16, 100, time.Microsecond, time.Millisecond, 1234567, time.Second, time.Hour, 1<<63 - 1} {
		i := tailIndex(d)
		if i < 0 || i >= tailBuckets {
			t.Fatalf("tailIndex(%d) = %d, outside [0,%d)", d, i, tailBuckets)
		}
		if i < prev {
			t.Fatalf("tailIndex not monotonic at %d", d)
		}
		prev = i
		if lo := tailLow(i); lo > d {
			t.Fatalf("tailLow(%d) = %d above %d", i, lo, d)
		}
		if i+1 < tailBuckets && tailLow(i+1) <= d {
			t.Fatalf("%d belongs above bucket %d (next starts %d)", d, i, tailLow(i+1))
		}
	}
	// Every bucket at most 12.5% wide above the exact range.
	for i := 8; i+1 < tailBuckets; i++ {
		lo, hi := tailLow(i), tailLow(i+1)
		if float64(hi-lo)/float64(lo) > 0.125+1e-9 {
			t.Fatalf("bucket %d is %d..%d, wider than 12.5%%", i, lo, hi)
		}
	}
	if tailIndex(-5) != 0 {
		t.Fatal("negative latency must land in bucket 0")
	}
}

// phasesOf builds phaseTimes: dns, connect, tls, ttfb, transfer (-1 = not paid).
func phasesOf(conn int8, d ...time.Duration) *phaseTimes {
	p := &phaseTimes{conn: conn}
	copy(p.d[:], d)
	return p
}

func TestTailCauseFindsServerWait(t *testing.T) {
	var a tailAcc
	ms := time.Millisecond
	// 990 typical requests: 2 ms of first byte, 0.2 ms transfer, reused.
	for range 990 {
		a.record(2200*time.Microsecond, 0, phasesOf(connReused, -1, -1, -1, 2*ms, 200*time.Microsecond), true)
	}
	// 10 slow ones: 50 ms of server wait, 2 of them on new connections.
	for i := range 10 {
		p := phasesOf(connReused, -1, -1, -1, 50*ms, 200*time.Microsecond)
		lat := 50200 * time.Microsecond
		if i < 2 {
			p = phasesOf(connNew, ms, ms, 2*ms, 50*ms, 200*time.Microsecond)
			lat += 4 * ms
		}
		a.record(lat, 0, p, i != 9)
	}
	c := a.cause()
	if c == nil {
		t.Fatal("no tail cause from 1000 requests")
	}
	if c.Tail.Requests != 10 || c.Tail.Failed != 1 || c.Tail.NewConns != 2 {
		t.Fatalf("tail group = %+v, want 10 requests, 1 failed, 2 new", c.Tail)
	}
	if c.Typical.Requests != 990 {
		t.Fatalf("typical group = %d requests, want 990", c.Typical.Requests)
	}
	if c.Tail.TTFBMs != 50 || c.Typical.TTFBMs != 2 {
		t.Fatalf("ttfb tail %v typical %v, want 50 and 2", c.Tail.TTFBMs, c.Typical.TTFBMs)
	}
	if c.Tail.ConnectMs != 0.2 || c.Tail.TLSMs != 0.4 {
		t.Fatalf("connect %v tls %v, want means over the group 0.2 and 0.4", c.Tail.ConnectMs, c.Tail.TLSMs)
	}
	sum := c.Tail.QueueMs + c.Tail.DNSMs + c.Tail.ConnectMs + c.Tail.TLSMs + c.Tail.TTFBMs + c.Tail.TransferMs + c.Tail.OtherMs
	if d := sum - c.Tail.LatencyMs; d > 0.01 || d < -0.01 {
		t.Fatalf("parts add to %v, latency %v", sum, c.Tail.LatencyMs)
	}
	if c.FromMs > 50.2 || c.FromMs < 45 {
		t.Fatalf("FromMs = %v, want the bucket bound just under 50.2", c.FromMs)
	}
}

func TestTailCauseQueueAndOther(t *testing.T) {
	var a tailAcc
	ms := time.Millisecond
	for range 1980 {
		a.record(ms, 0, phasesOf(connReused, -1, -1, -1, 900*time.Microsecond, 100*time.Microsecond), true)
	}
	// Slow: 30 ms queued before sending, plus 5 ms unaccounted (pool wait).
	for range 20 {
		a.record(36*ms, 30*ms, phasesOf(connReused, -1, -1, -1, 900*time.Microsecond, 100*time.Microsecond), true)
	}
	c := a.cause()
	if c == nil || c.Tail.QueueMs != 30 || c.Tail.OtherMs != 5 || c.Typical.QueueMs != 0 {
		t.Fatalf("cause = %+v", c)
	}
}

func TestTailCauseNeedsEnoughAndSpread(t *testing.T) {
	var few tailAcc
	for range tailMinRequests - 1 {
		few.record(time.Millisecond, 0, phasesOf(connReused, -1, -1, -1, time.Millisecond, 0), true)
	}
	if few.cause() != nil {
		t.Fatal("a tail cause from fewer than tailMinRequests requests")
	}
	var flat tailAcc
	for range 5000 {
		flat.record(time.Millisecond, 0, phasesOf(connReused, -1, -1, -1, time.Millisecond, 0), true)
	}
	if flat.cause() != nil {
		t.Fatal("one bucket holds both groups: no tail to explain")
	}
	var none tailAcc
	if none.cause() != nil {
		t.Fatal("empty accumulator gave a cause")
	}
}

func TestTailWireMergesExactly(t *testing.T) {
	var a, b, all tailAcc
	ms := time.Millisecond
	for i := range 3000 {
		lat := time.Duration(1+i%100) * ms
		p := phasesOf(connReused, -1, -1, -1, lat/2, lat/4)
		if i%2 == 0 {
			a.record(lat, 0, p, true)
		} else {
			b.record(lat, ms, p, i%7 != 0)
		}
		if i%2 == 0 {
			all.record(lat, 0, p, true)
		} else {
			all.record(lat, ms, p, i%7 != 0)
		}
	}
	raw, err := json.Marshal(append(a.encode(), b.encode()...))
	if err != nil {
		t.Fatal(err)
	}
	var ws []TailWire
	if err := json.Unmarshal(raw, &ws); err != nil {
		t.Fatal(err)
	}
	ws = append(ws, TailWire{I: -1, N: 5, Sum: make([]int64, tailParts)}, TailWire{I: 3, N: 1, Sum: []int64{1}}) // ignored
	var m tailAcc
	m.mergeWire(ws)
	got, want := m.cause(), all.cause()
	if got == nil || want == nil || *got != *want {
		t.Fatalf("wire merge %+v, direct %+v", got, want)
	}
}

func BenchmarkTailRecord(b *testing.B) {
	var a tailAcc
	p := phasesOf(connReused, -1, -1, -1, time.Millisecond, 100*time.Microsecond)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		a.record(time.Duration(1000+i%100000)*time.Microsecond, 0, p, true)
	}
}
