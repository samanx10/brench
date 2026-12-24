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
