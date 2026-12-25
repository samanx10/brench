package insights

import (
	"math"
	"strconv"
	"strings"
)

// fmtMs formats a latency with 3 significant digits, in seconds from 1 s.
func fmtMs(v float64) string {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0) || v < 0:
		return "n/a"
	case v == 0:
		return "0 ms"
	case v < 1:
		return strconv.FormatFloat(v, 'f', 3, 64) + " ms"
	case v < 10:
		return strconv.FormatFloat(v, 'f', 2, 64) + " ms"
	case v < 100:
		return strconv.FormatFloat(v, 'f', 1, 64) + " ms"
	case v < 1000:
		return strconv.FormatFloat(v, 'f', 0, 64) + " ms"
	case v < 10000:
		return strconv.FormatFloat(v/1000, 'f', 2, 64) + " s"
	}
	return strconv.FormatFloat(v/1000, 'f', 1, 64) + " s"
}

// pageMs formats a latency in ms exactly like the web page's fmtMs
// (web/js/util.js), so the live line and the tiles under it agree: four
// significant digits from 1 ms, thousands separators from 1,000 ms, and
// below 1 ms three significant digits without padding past the 1 µs unit.
func pageMs(v float64) string {
	a := math.Abs(v)
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return "n/a"
	case v == 0:
		return "0"
	case a >= 1000:
		return fmtInt(int64(math.Round(v)))
	case a >= 1:
		return strconv.FormatFloat(v, 'f', 3-int(math.Floor(math.Log10(a))), 64)
	case a < 0.001:
		return "< 0.001"
	}
	s := strconv.FormatFloat(v, 'f', 2-int(math.Floor(math.Log10(a))), 64)
	for len(s)-strings.IndexByte(s, '.')-1 > 3 && strings.HasSuffix(s, "0") {
		s = s[:len(s)-1]
	}
	return s
}

// fmtRate: one decimal below 100, thousands separators above.
func fmtRate(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "n/a"
	}
	if v < 100 {
		return strconv.FormatFloat(v, 'f', 1, 64)
	}
	return fmtInt(int64(math.Round(v)))
}

func fmtInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func fmtPct(v float64) string {
	switch {
	case v > 0 && v < 0.01:
		return "<0.01%"
	case v < 1:
		return strings.TrimSuffix(strings.TrimRight(strconv.FormatFloat(v, 'f', 2, 64), "0"), ".") + "%"
	case v < 10:
		return strings.TrimSuffix(strings.TrimRight(strconv.FormatFloat(v, 'f', 1, 64), "0"), ".") + "%"
	}
	return strconv.FormatFloat(v, 'f', 0, 64) + "%"
}

func fmtX(x float64) string {
	if x >= 10 {
		return strconv.FormatFloat(x, 'f', 0, 64) + "x"
	}
	return strconv.FormatFloat(x, 'f', 1, 64) + "x"
}

func fmtSec(v float64) string {
	if v == math.Trunc(v) {
		return strconv.FormatFloat(v, 'f', 0, 64) + " s"
	}
	if v < 10 {
		return strconv.FormatFloat(v, 'f', 1, 64) + " s"
	}
	return strconv.FormatFloat(v, 'f', 0, 64) + " s"
}

// NiceRate rounds a suggested rate down to 2 significant digits (at least
// 1), the way every finding suggests a --rate.
func NiceRate(v float64) int { return niceRate(v) }

// niceRate rounds a suggested rate down to 2 significant digits (at least 1).
func niceRate(v float64) int {
	if v < 1 {
		return 1
	}
	mag := math.Pow(10, math.Floor(math.Log10(v))-1)
	if mag < 1 {
		mag = 1
	}
	return int(math.Floor(v/mag) * mag)
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	for i := 1; i < len(s); i++ { // insertion sort: inputs are tiny
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// shellWord quotes s for a POSIX shell when it holds anything but letters,
// digits and @%+=:,./_- : a URL with & or {a,b} printed bare in a suggested
// command runs something else when pasted.
func shellWord(s string) string {
	if s == "" {
		return "''"
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		safe := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("@%+=:,./_-", c) >= 0
		if !safe {
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}
