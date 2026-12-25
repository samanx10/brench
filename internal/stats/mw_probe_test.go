package stats

import (
	"math"
	"testing"
)

// permP: exact two-sided permutation p of |U - mu| over all splits (handles ties).
func permP(a, b []float64) float64 {
	all := append(append([]float64{}, a...), b...)
	n, n1 := len(all), len(a)
	uOf := func(x, y []float64) float64 {
		var u float64
		for _, p := range x {
			for _, q := range y {
				if p > q {
					u++
				} else if p == q {
					u += .5
				}
			}
		}
		return u
	}
	mu := float64(n1*(n-n1)) / 2
	obs := math.Abs(uOf(a, b) - mu)
	var hit, tot float64
	for mask := 0; mask < 1<<n; mask++ {
		if popc(mask) != n1 {
			continue
		}
		var x, y []float64
		for i := range n {
			if mask&(1<<i) != 0 {
				x = append(x, all[i])
			} else {
				y = append(y, all[i])
			}
		}
		tot++
		if math.Abs(uOf(x, y)-mu) >= obs-1e-9 {
			hit++
		}
	}
	return hit / tot
}

func popc(x int) int {
	c := 0
	for ; x > 0; x &= x - 1 {
		c++
	}
	return c
}

// Small samples with ties (rounds' error rates are often all 0) used the
// normal approximation, which is anti-conservative there: {1,1,2,2} vs
// {2,3,3,3} gave p = 0.047 (significant at 0.05) against an exact 0.086.
// The p-value must equal the brute-force permutation p.
func TestMannWhitneyTiesSmallNIsExact(t *testing.T) {
	cases := [][2][]float64{
		{{0, 0, 0, 0}, {0.1, 0.2, 0.3, 0.4}},
		{{0, 0, 0, 0}, {0, 0, 0, 0.1}},
		{{0, 0, 0, 0}, {0, 0, 0.1, 0.1}},
		{{0, 0, 0, 0}, {0.1, 0.1, 0.1, 0.1}},
		{{0, 0, 0, 0, 0, 0}, {0, 0, 0.2, 0.1, 0.3, 0.1}},
		{{1, 1, 2, 2}, {2, 3, 3, 3}},
		{{5, 5, 5}, {5, 5, 5, 5}},
		{{1, 2, 2, 3, 3, 3, 4}, {2, 3, 4, 4, 5, 5}},
	}
	for _, c := range cases {
		r := MannWhitney(c[0], c[1])
		want := permP(c[0], c[1])
		if math.Abs(r.P-want) > 1e-9 || !r.Exact {
			t.Errorf("%v vs %v: p %.4f (exact %v), permutation p %.4f", c[0], c[1], r.P, r.Exact, want)
		}
	}
	if p := MannWhitney([]float64{1, 1, 2, 2}, []float64{2, 3, 3, 3}).P; p < 0.05 {
		t.Errorf("{1,1,2,2} vs {2,3,3,3}: p %.4f, not significant at 0.05", p)
	}
}
