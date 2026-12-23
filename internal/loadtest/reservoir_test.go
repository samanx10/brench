package loadtest

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

// TestReservoirUniform feeds 0..n-1 through four shard reservoirs with very
// different traffic (one shard gets most requests, as a hot worker would) and
// checks that the merged sample is uniform over all requests: a chi-square
// test over 10 equal-width bins of the request index, repeated over seeds.
func TestReservoirUniform(t *testing.T) {
	const (
		n     = 200_000
		k     = 2000
		bins  = 10
		seeds = 20
	)
	var worst float64
	failures := 0
	for seed := uint64(0); seed < seeds; seed++ {
		rng := rand.New(rand.NewPCG(seed, 99))
		shards := make([]*sampleReservoir, 4)
		for i := range shards {
			r := newSampleReservoir(k)
			shards[i] = &r
		}
		for i := 0; i < n; i++ {
			// 70% of requests on shard 0, the rest spread over 1..3.
			s := 0
			if rng.IntN(10) >= 7 {
				s = 1 + rng.IntN(3)
			}
			key := rng.Uint64()
			if shards[s].wants(key) {
				shards[s].offer(sampleItem{key: key, offset: time.Duration(i) * time.Microsecond, step: -1})
			}
		}
		got := mergeSamples(shards, k, nil)
		if len(got) != k {
			t.Fatalf("merged %d samples, want %d", len(got), k)
		}
		var counts [bins]int
		for i, s := range got {
			idx := int(math.Round(s.T * 1e6)) // offset was the request index in µs
			counts[idx*bins/n]++
			if i > 0 && s.T < got[i-1].T {
				t.Fatalf("samples not ordered by time")
			}
		}
		exp := float64(k) / bins
		var chi float64
		for _, c := range counts {
			chi += (float64(c) - exp) * (float64(c) - exp) / exp
		}
		worst = math.Max(worst, chi)
		// chi-square, 9 degrees of freedom: p = 0.001 at 27.88.
		if chi > 27.88 {
			failures++
		}
	}
	if failures > 1 {
		t.Fatalf("%d/%d seeds failed the uniformity test (worst chi2 %.1f)", failures, seeds, worst)
	}
}

func TestReservoirSmallerThanK(t *testing.T) {
	r := newSampleReservoir(10)
	for i := 0; i < 3; i++ {
		r.offer(sampleItem{key: uint64(i), offset: time.Duration(3-i) * time.Second, status: 200, step: -1})
	}
	got := mergeSamples([]*sampleReservoir{&r}, 10, nil)
	if len(got) != 3 || got[0].T != 1 || got[2].T != 3 {
		t.Fatalf("got %+v", got)
	}
}

func TestReservoirStepNames(t *testing.T) {
	r := newSampleReservoir(10)
	r.offer(sampleItem{key: 1, step: 1})
	r.offer(sampleItem{key: 2, step: -1})
	got := mergeSamples([]*sampleReservoir{&r}, 10, []string{"GET /a", "GET /b"})
	names := map[string]bool{}
	for _, s := range got {
		names[s.Step] = true
	}
	if !names["GET /b"] || !names[""] {
		t.Fatalf("step names %+v", got)
	}
}
