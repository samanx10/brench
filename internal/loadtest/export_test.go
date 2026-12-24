package loadtest

import (
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestHistogramEncodeDecodeRoundTrip(t *testing.T) {
	var h Histogram
	for i := 1; i <= 10000; i++ {
		h.Record(time.Duration(i*37) * time.Microsecond)
	}
	got, err := DecodeHistogram(h.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if got.Stats() != h.Stats() {
		t.Fatalf("stats differ: %+v vs %+v", got.Stats(), h.Stats())
	}
	bad := h.Encode()
	bad.Count++
	if _, err := DecodeHistogram(bad); err == nil {
		t.Fatal("expected count mismatch error")
	}
	bad = h.Encode()
	bad.Buckets[0][0] = -1
	if _, err := DecodeHistogram(bad); err == nil {
		t.Fatal("expected bad index error")
	}
}

func TestMergePartialsIsExact(t *testing.T) {
	var a, b, all Histogram
	for i := 1; i <= 3000; i++ {
		d := time.Duration(i) * time.Millisecond / 10
		if i%2 == 0 {
			a.Record(d)
		} else {
			b.Record(d * 3)
			d *= 3
		}
		all.Record(d)
	}
	pa := &Partial{Status: models.StatusCompleted, DurationSec: 2, OK: a.Count(), Latency: a.Encode(), StatusCodes: map[int]int64{200: a.Count()}}
	pb := &Partial{Status: models.StatusCompleted, DurationSec: 2, OK: b.Count(), Latency: b.Encode(), StatusCodes: map[int]int64{200: b.Count()}}
	fr, err := MergePartials(models.Test{ID: "x", Status: models.StatusCompleted}, []*Partial{pa, pb})
	if err != nil {
		t.Fatal(err)
	}
	if fr.Latency != all.Stats() {
		t.Fatalf("merged latency %+v, want %+v", fr.Latency, all.Stats())
	}
	if fr.Metrics.TotalRequests != 3000 || fr.StatusCodes[200] != 3000 || fr.Throughput != 1500 {
		t.Fatalf("counts: total %d, 200s %d, throughput %v", fr.Metrics.TotalRequests, fr.StatusCodes[200], fr.Throughput)
	}
}

func TestEncodeSinceAddsUpToTheWhole(t *testing.T) {
	var prev, cur Histogram
	for i := 1; i <= 500; i++ {
		d := time.Duration(i*37%1000) * time.Microsecond * 13
		cur.Record(d)
		if i <= 200 {
			prev.Record(d)
		}
	}
	e, ok := cur.EncodeSince(&prev)
	if !ok || e.Count != 300 {
		t.Fatalf("ok %v count %d", ok, e.Count)
	}
	inc, err := DecodeHistogram(e)
	if err != nil {
		t.Fatal(err)
	}
	var sum Histogram
	sum.Merge(&prev)
	sum.Merge(inc)
	if sum.Stats() != cur.Stats() {
		t.Fatalf("prev+increment %+v, want %+v", sum.Stats(), cur.Stats())
	}
	// Not a superset: ok is false.
	if _, ok := prev.EncodeSince(&cur); ok {
		t.Fatal("a smaller histogram must not encode as an increment")
	}
	if e, ok := cur.EncodeSince(nil); !ok || e.Count != 500 {
		t.Fatal("nil prev must encode everything")
	}
}
