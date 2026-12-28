package loadtest

import (
	"encoding/json"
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

// Weighted picks that waited for a value are counted per agent; the controller
// sums them per step, and they survive the wire (JSON) on the way.
func TestMergePartialsSumsSkippedSteps(t *testing.T) {
	part := func(okA, skipA, okB, skipB int64) *Partial {
		var ha, hb Histogram
		for i := int64(0); i < okA; i++ {
			ha.Record(time.Millisecond)
		}
		for i := int64(0); i < okB; i++ {
			hb.Record(2 * time.Millisecond)
		}
		p := &Partial{Status: models.StatusCompleted, DurationSec: 1, OK: okA + okB, Steps: []PartialStep{
			{Name: "login", OK: okA, Latency: ha.Encode(), StatusCodes: map[int]int64{200: okA}, Skipped: skipA},
			{Name: "item", OK: okB, Latency: hb.Encode(), StatusCodes: map[int]int64{200: okB}, Skipped: skipB, Renewals: skipB / 2},
		}}
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var back Partial
		if err := json.Unmarshal(data, &back); err != nil {
			t.Fatal(err)
		}
		return &back
	}
	fr, err := MergePartials(models.Test{ID: "x", Status: models.StatusCompleted}, []*Partial{part(5, 0, 40, 7), part(6, 0, 30, 4)})
	if err != nil {
		t.Fatal(err)
	}
	if len(fr.Steps) != 2 {
		t.Fatalf("steps: %+v", fr.Steps)
	}
	if got := fr.Steps[0]; got.Name != "login" || got.Skipped != 0 || got.Requests != 11 {
		t.Errorf("login: %+v", got)
	}
	if got := fr.Steps[1]; got.SessionRenewals != 5 {
		t.Errorf("item: session renewals %d, want 3+2", got.SessionRenewals)
	}
	if got := fr.Steps[1]; got.Name != "item" || got.Skipped != 11 || got.Requests != 70 {
		t.Errorf("item: skipped %d requests %d, want 11 and 70", got.Skipped, got.Requests)
	}
	if fr.Metrics.TotalRequests != 81 {
		t.Errorf("skipped picks must not count as requests: total %d", fr.Metrics.TotalRequests)
	}
}
