package main

import (
	"reflect"
	"testing"
)

func TestFmtMs3(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{
		{1.061, "1.06 ms"},
		{5.279, "5.28 ms"},
		{22.511, "22.5 ms"},
		{344.575, "345 ms"},
		{627.609, "628 ms"},
		{0.5, "0.50 ms"},
	} {
		if got := fmtMs3(c.in); got != c.want {
			t.Errorf("fmtMs3(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestGroupThousands(t *testing.T) {
	for _, c := range []struct {
		in   int64
		want string
	}{{0, "0"}, {999, "999"}, {1000, "1,000"}, {63941, "63,941"}, {1234567, "1,234,567"}} {
		if got := groupThousands(c.in); got != c.want {
			t.Errorf("groupThousands(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRebin(t *testing.T) {
	type bucket = struct {
		LeMs  float64 `json:"leMs"`
		Count int64   `json:"count"`
	}
	got := rebin([]bucket{
		{0.001, 5}, // below the axis: first bin
		{0.05, 1},  // the low edge: first bin
		{1, 2},     // (log10 1 - log10 0.05) / (log10 1000 - log10 0.05) * 48 = 14.5
		{999, 3},   // last bin
		{5000, 4},  // above the axis: last bin
		{0, 100},   // ignored
		{1000, 0},  // empty bucket
	})
	want := make([]int64, histBins)
	want[0] = 6
	want[14] = 2
	want[47] = 7
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rebin = %v, want %v", got, want)
	}
}

func TestLandingTableMatchesCaseStudy(t *testing.T) {
	t.Chdir("../..")
	for _, name := range []string{"closed", "open"} {
		r, err := readLandingRun(name)
		if err != nil {
			t.Fatal(err)
		}
		var n int64
		for _, b := range r.Bins {
			n += b
		}
		if n != r.Count {
			t.Errorf("%s: bins hold %d requests, the run %d", name, n, r.Count)
		}
	}
}
