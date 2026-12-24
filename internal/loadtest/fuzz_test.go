package loadtest

import (
	"encoding/binary"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// durationsFrom turns fuzz bytes into durations, 8 bytes each. The top bit is
// kept so negative and enormous values (clamped by Record) are exercised too.
func durationsFrom(b []byte) []time.Duration {
	var out []time.Duration
	for len(b) >= 8 {
		out = append(out, time.Duration(int64(binary.LittleEndian.Uint64(b))))
		b = b[8:]
	}
	return out
}

func le64(vs ...int64) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.LittleEndian.AppendUint64(b, uint64(v))
	}
	return b
}

// checkStats asserts the summary invariants every report relies on.
func checkStats(t *testing.T, h *Histogram) {
	t.Helper()
	s := h.Stats()
	if s.Count != h.Count() {
		t.Fatalf("stats count %d, histogram %d", s.Count, h.Count())
	}
	if h.Count() == 0 {
		return
	}
	seq := []float64{s.Min, s.P50, s.P90, s.P95, s.P99, s.P999, s.Max}
	for i := 1; i < len(seq); i++ {
		if seq[i] < seq[i-1] {
			t.Fatalf("percentiles not monotonic: min,p50,p90,p95,p99,p999,max = %v", seq)
		}
	}
	var n int64
	for _, b := range h.Buckets(40) {
		if b.Count < 0 {
			t.Fatalf("negative bar %+v", b)
		}
		n += b.Count
	}
	if n != h.Count() {
		t.Fatalf("bars hold %d values, histogram %d", n, h.Count())
	}
}

// FuzzHistogramRoundTrip: Encode/Decode is lossless and Merge adds exactly,
// both directly and through the wire format used by distributed agents.
func FuzzHistogramRoundTrip(f *testing.F) {
	f.Add(le64(1_000_000, 2_000_000, 5_000_000), 1)
	f.Add(le64(0, -5, 1<<62, int64(time.Hour)*3, 999, 1000, 1001), 3)
	f.Add([]byte{}, 0)
	f.Fuzz(func(t *testing.T, raw []byte, split int) {
		ds := durationsFrom(raw)
		if split < 0 {
			split = -split
		}
		if len(ds) > 0 {
			split %= len(ds) + 1
		} else {
			split = 0
		}
		var a, b, all Histogram
		for i, d := range ds {
			if i < split {
				a.Record(d)
			} else {
				b.Record(d)
			}
			all.Record(d)
		}
		for _, h := range []*Histogram{&a, &b} {
			enc := h.Encode()
			// The wire format is JSON: go through it like an agent does.
			js, err := json.Marshal(enc)
			if err != nil {
				t.Fatal(err)
			}
			var back EncodedHistogram
			if err := json.Unmarshal(js, &back); err != nil {
				t.Fatal(err)
			}
			d, err := DecodeHistogram(back)
			if err != nil {
				t.Fatalf("decode of an encoded histogram failed: %v", err)
			}
			if !reflect.DeepEqual(d.Encode(), enc) {
				t.Fatalf("round trip changed the histogram:\n%+v\n%+v", d.Encode(), enc)
			}
			if d.Stats() != h.Stats() {
				t.Fatalf("round trip changed stats: %+v vs %+v", d.Stats(), h.Stats())
			}
		}
		var m Histogram
		m.Merge(&a)
		m.Merge(&b)
		if m.Count() != a.Count()+b.Count() || m.Count() != int64(len(ds)) {
			t.Fatalf("merge count %d, want %d+%d", m.Count(), a.Count(), b.Count())
		}
		// Merging is exact: same buckets, count, min and max as recording
		// everything in one histogram. (Float sums may differ in the last bit
		// because addition order differs, so they are not compared.)
		me, ae := m.Encode(), all.Encode()
		if !reflect.DeepEqual(me.Buckets, ae.Buckets) || me.Count != ae.Count || me.MinNs != ae.MinNs || me.MaxNs != ae.MaxNs {
			t.Fatalf("merge differs from single histogram:\n%+v\n%+v", me, ae)
		}
		for _, q := range []float64{0, 0.5, 0.9, 0.99, 0.999, 1} {
			if m.Quantile(q) != all.Quantile(q) {
				t.Fatalf("q%v merged %v, single %v", q, m.Quantile(q), all.Quantile(q))
			}
		}
		checkStats(t, &m)
	})
}

// FuzzDecodeHistogram feeds arbitrary wire data (as a remote agent could) to
// DecodeHistogram. Anything it accepts must be a sane histogram.
func FuzzDecodeHistogram(f *testing.F) {
	var h Histogram
	for _, d := range []time.Duration{time.Millisecond, 3 * time.Millisecond, time.Second} {
		h.Record(d)
	}
	js, _ := json.Marshal(h.Encode())
	f.Add(js)
	f.Add([]byte(`{"b":[[0,1]],"n":1,"min":0,"max":500}`))
	f.Add([]byte(`{"b":[[0,9223372036854775807],[1,9223372036854775807],[2,2]],"n":0}`))
	f.Add([]byte(`{"b":[[5,1]],"n":1,"min":9000,"max":10}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var e EncodedHistogram
		if json.Unmarshal(data, &e) != nil {
			return
		}
		d, err := DecodeHistogram(e)
		if err != nil {
			return
		}
		checkStats(t, d)
		// Accepted input survives a second round trip unchanged.
		d2, err := DecodeHistogram(d.Encode())
		if err != nil {
			t.Fatalf("re-decode failed: %v", err)
		}
		if d2.Stats() != d.Stats() {
			t.Fatalf("second round trip changed stats")
		}
		var m Histogram
		m.Merge(d)
		m.Merge(d)
		if m.Count() != 2*d.Count() {
			t.Fatalf("merge count %d, want %d", m.Count(), 2*d.Count())
		}
	})
}

// FuzzExtract exercises the scenario extractor: decoding a response body and
// resolving a dot path in it, as `extract:` does between steps.
func FuzzExtract(f *testing.F) {
	f.Add([]byte(`{"data":{"token":"abc","id":12345678901234}}`), "data.token")
	f.Add([]byte(`{"id":12345678901234}`), ".id")
	f.Add([]byte(`[1,2,3]`), "0")
	f.Add([]byte(`{"a":{"b":null}}`), "a.b")
	f.Add([]byte(`{"":{"":1}}`), "..")
	f.Add([]byte(`not json`), "x")
	f.Fuzz(func(t *testing.T, body []byte, path string) {
		v, ok := decodeJSON(body)
		if !ok {
			return
		}
		got, found := lookupJSON(v, path)
		if found {
			if got == nil {
				t.Fatalf("lookup %q reported a nil value as found", path)
			}
			_ = jsonString(got)
		}
		// Wrapping the document one level deeper must not change the answer.
		wrapped := map[string]any{"w": v}
		p := path
		if len(p) > 0 && p[0] == '.' {
			p = p[1:]
		}
		if p == "" {
			return
		}
		got2, found2 := lookupJSON(wrapped, "w."+p)
		if found2 != found || (found && jsonString(got2) != jsonString(got)) {
			t.Fatalf("lookup %q: direct (%v,%v) vs wrapped (%v,%v)", path, got, found, got2, found2)
		}
	})
}

// FuzzConfigPlan: any config the validator accepts must build a run plan
// without panicking. Private targets are allowed so no DNS lookups happen.
func FuzzConfigPlan(f *testing.F) {
	f.Add([]byte(`{"url":"http://127.0.0.1:1/","workers":2,"durationSeconds":1}`))
	f.Add([]byte(`{"url":"http://127.0.0.1:1/x?id={{.Iter}}","method":"POST","body":"{{.Vars.a}}","headers":{"A":"{{.Iter}}"},"workers":1,"durationSeconds":1}`))
	f.Add([]byte(`{"executor":"constant-rate","requestsPerSecond":100,"url":"http://h/","durationSeconds":1}`))
	f.Add([]byte(`{"scenario":{"mode":"sequence","steps":[{"url":"http://h/a","extract":{"t":"data.token"}},{"url":"http://h/b?t={{.Vars.t}}","thinkTimeMs":5}]},"durationSeconds":1,"workers":1}`))
	f.Add([]byte(`{"scenario":{"steps":[{"url":"http://h/a","weight":0},{"url":"http://h/b","weight":0}]},"durationSeconds":1,"workers":1}`))
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	f.Fuzz(func(t *testing.T, data []byte) {
		var cfg models.TestConfig
		if json.Unmarshal(data, &cfg) != nil {
			return
		}
		if ValidateConfig(cfg, limits) != nil {
			return
		}
		cfg = normalizeConfig(cfg, limits)
		p, err := newPlan(cfg)
		if err != nil {
			return
		}
		if len(p.steps) == 0 {
			t.Fatal("accepted config produced a plan with no steps")
		}
		if len(p.steps) > 1 && !p.sequence && p.totalWeight <= 0 {
			t.Fatalf("weighted plan with total weight %d", p.totalWeight)
		}
		if c := concurrency(cfg); c <= 0 {
			t.Fatalf("accepted config has concurrency %d", c)
		}
	})
}
