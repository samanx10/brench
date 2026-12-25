package stats

import (
	"math"
	"testing"
)

func TestSummarize(t *testing.T) {
	s := Summarize([]float64{4, 1, 3, 2})
	if s.N != 4 || s.Median != 2.5 || s.Min != 1 || s.Max != 4 || s.Mean != 2.5 {
		t.Fatalf("%+v", s)
	}
	if math.Abs(s.StdDev-1.2909944) > 1e-6 {
		t.Fatalf("stddev %v", s.StdDev)
	}
	if (Summarize(nil) != Summary{}) {
		t.Fatal("empty")
	}
}

func TestMannWhitneyExactKnownValue(t *testing.T) {
	// Fully separated samples of 5 vs 5: U = 0, two-sided exact p = 2/252.
	a := []float64{1, 2, 3, 4, 5}
	b := []float64{6, 7, 8, 9, 10}
	r := MannWhitney(a, b)
	if !r.Exact || r.U != 0 {
		t.Fatalf("%+v", r)
	}
	if math.Abs(r.P-2.0/252.0) > 1e-9 {
		t.Fatalf("p = %v, want %v", r.P, 2.0/252.0)
	}
	if r.Effect != 1 {
		t.Fatalf("effect %v", r.Effect)
	}
}

func TestMannWhitneyIdenticalIsNotSignificant(t *testing.T) {
	a := []float64{5, 5, 5, 5, 5, 5}
	r := MannWhitney(a, a)
	if r.P < 0.5 {
		t.Fatalf("identical samples p = %v", r.P)
	}
}

func TestMannWhitneyLargeShifted(t *testing.T) {
	var a, b []float64
	for i := 0; i < 50; i++ {
		a = append(a, 10+float64(i%7)*0.1)
		b = append(b, 12+float64(i%5)*0.1)
	}
	r := MannWhitney(a, b)
	if r.Exact || r.P > 1e-6 {
		t.Fatalf("%+v", r)
	}
}

func TestBootstrapRatio(t *testing.T) {
	a := []float64{10, 11, 9, 10, 10.5, 9.5}
	b := []float64{20, 22, 18, 20, 21, 19}
	ci := BootstrapMedianRatio(a, b, 0.95, 2000, 42)
	if ci.Ratio != 2 || ci.Low > 2 || ci.High < 2 || ci.Low < 1.5 || ci.High > 2.5 {
		t.Fatalf("%+v", ci)
	}
}

func TestCompare(t *testing.T) {
	a := []float64{10, 11, 9, 10, 10.5, 9.5}
	b := []float64{20, 22, 18, 20, 21, 19}
	if v, _, _ := Compare(a, b, 0.05, 0.05); v != VerdictBSlower {
		t.Fatalf("got %v", v)
	}
	if v, _, _ := Compare(b, a, 0.05, 0.05); v != VerdictBFaster {
		t.Fatalf("got %v", v)
	}
	if v, _, _ := Compare(a, a, 0.05, 0.05); v != VerdictSame {
		t.Fatalf("got %v", v)
	}
	if v, _, _ := Compare(a[:2], b, 0.05, 0.05); v != VerdictTooFewNs {
		t.Fatalf("got %v", v)
	}
}

func TestWilcoxonSignedRank(t *testing.T) {
	// All 6 differences positive: the most extreme of 2^6 patterns, two-sided.
	r := WilcoxonSignedRank([]float64{1, 2, 3, 4, 5, 6})
	if math.Abs(r.P-2.0/64) > 1e-12 || r.W != 21 || r.N != 6 {
		t.Fatalf("all positive: %+v", r)
	}
	// Five pairs can never reach p < 0.05.
	if r := WilcoxonSignedRank([]float64{1, 2, 3, 4, 5}); r.P < 0.05 {
		t.Fatalf("n=5 min p = %v", r.P)
	}
	// Symmetric differences: no evidence.
	if r := WilcoxonSignedRank([]float64{-3, -2, -1, 1, 2, 3}); r.P < 0.99 {
		t.Fatalf("symmetric: %+v", r)
	}
	// Zeros are dropped; ties get mid-ranks and still give an exact p in (0,1].
	r = WilcoxonSignedRank([]float64{0, 0, 1, 1, 1, 1, 1, 1, 1})
	if r.N != 7 || math.Abs(r.P-2.0/128) > 1e-12 {
		t.Fatalf("ties: %+v", r)
	}
	if r := WilcoxonSignedRank([]float64{0, 1}); r.P != 1 {
		t.Fatalf("one non-zero: %+v", r)
	}
	// Known value: d = 1..8 with the smallest negative, W+ = 35 of 36.
	// Patterns with W+ >= 35: {35, 36} -> 2 of 256, two-sided 4/256.
	r = WilcoxonSignedRank([]float64{-1, 2, 3, 4, 5, 6, 7, 8})
	if math.Abs(r.P-4.0/256) > 1e-12 {
		t.Fatalf("known: %+v", r)
	}
}

func TestFormatP(t *testing.T) {
	for _, c := range []struct {
		p    float64
		want string
	}{
		{0.0531, "0.053"}, {0.0499, "0.049"}, {0.04999, "0.049"}, {0.05, "0.050"},
		{0.0261, "0.026"}, {0.0022, "0.0022"}, {0.00216, "0.0022"}, {0.0009, "< 0.001"},
		{0.41, "0.41"}, {0.999, "1.0"}, {1, "1.0"}, {0.1, "0.10"}, {math.NaN(), "n/a"},
	} {
		if got := FormatP(c.p); got != c.want {
			t.Errorf("FormatP(%v) = %q, want %q", c.p, got, c.want)
		}
	}
}
