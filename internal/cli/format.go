package cli

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// style wraps text in ANSI SGR codes when enabled. Width calculations always
// use the plain text, so colours never break alignment.
type style struct{ on bool }

func (s style) wrap(code, t string) string {
	if !s.on || t == "" {
		return t
	}
	return "\x1b[" + code + "m" + t + "\x1b[0m"
}

func (s style) bold(t string) string   { return s.wrap("1", t) }
func (s style) dim(t string) string    { return s.wrap("2", t) }
func (s style) red(t string) string    { return s.wrap("31", t) }
func (s style) green(t string) string  { return s.wrap("32", t) }
func (s style) yellow(t string) string { return s.wrap("33", t) }
func (s style) cyan(t string) string   { return s.wrap("36", t) }
func (s style) head(t string) string   { return s.wrap("1;36", t) }

// fmtInt formats n with thousands separators: 1234567 -> "1,234,567".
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

// fmtRate formats a rate with one decimal and thousands separators.
func fmtRate(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "-"
	}
	if v >= 999.95 {
		// "46,658.0 req/s": the tenth adds nothing at thousands
		return fmtInt(int64(math.Round(v)))
	}
	whole := int64(v)
	frac := int64(math.Round((v - float64(whole)) * 10))
	if frac == 10 {
		whole++
		frac = 0
	}
	return fmt.Sprintf("%s.%d", fmtInt(whole), frac)
}

// fmtMs prints a latency in milliseconds with 3 significant digits (the HDR
// histogram precision), switching to seconds at 1 s.
func fmtMs(v float64) string {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return "-"
	case v <= 0:
		return "0 ms"
	case v < 1:
		return fmt.Sprintf("%.3f ms", v)
	case v < 10:
		return fmt.Sprintf("%.2f ms", v)
	case v < 100:
		return fmt.Sprintf("%.1f ms", v)
	case v < 1000:
		return fmt.Sprintf("%.0f ms", v)
	case v < 10000:
		return fmt.Sprintf("%.2f s", v/1000)
	case v < 100000:
		return fmt.Sprintf("%.1f s", v/1000)
	default:
		return fmt.Sprintf("%.0f s", v/1000)
	}
}

func fmtPct(v float64) string {
	if v >= 99.995 && v < 100 {
		return "99.99%"
	}
	return fmt.Sprintf("%.2f%%", v)
}

// fmtSeconds prints a duration given in seconds: 10 -> "10 s", 9.98 -> "9.98 s".
func fmtSeconds(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.0f s", v)
	}
	if v < 10 {
		return fmt.Sprintf("%.2f s", v)
	}
	return fmt.Sprintf("%.1f s", v)
}

func width(s string) int { return utf8.RuneCountInString(s) }

func padRight(s string, n int) string {
	if w := width(s); w < n {
		return s + strings.Repeat(" ", n-w)
	}
	return s
}

func padLeft(s string, n int) string {
	if w := width(s); w < n {
		return strings.Repeat(" ", n-w) + s
	}
	return s
}

// wrapText breaks s into lines of at most n runes on spaces.
func wrapText(s string, n int) []string {
	var lines []string
	var cur strings.Builder
	// a number and its unit ("0.886 ms") never split across lines
	for _, word := range keepUnits(strings.Fields(s)) {
		if cur.Len() > 0 && width(cur.String())+1+width(word) > n {
			lines = append(lines, cur.String())
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteByte(' ')
		}
		cur.WriteString(word)
	}
	if cur.Len() > 0 {
		lines = append(lines, cur.String())
	}
	return lines
}

var sparkRunes = []rune("▁▂▃▄▅▆▇█")

// sparkline maps values onto eight block heights between 0 and the maximum.
func sparkline(vals []float64) string {
	if len(vals) == 0 {
		return ""
	}
	maxV := 0.0
	for _, v := range vals {
		if v > maxV {
			maxV = v
		}
	}
	var b strings.Builder
	for _, v := range vals {
		i := 0
		if maxV > 0 && v > 0 {
			i = int(math.Round(v / maxV * float64(len(sparkRunes)-1)))
			if i == 0 {
				i = 1 // a non-zero value never looks like an empty second
			}
		}
		b.WriteRune(sparkRunes[i])
	}
	return b.String()
}

// shrink reduces vals to at most n points, combining neighbours with agg.
func shrink(vals []float64, n int, agg func([]float64) float64) []float64 {
	if len(vals) <= n || n <= 0 {
		return vals
	}
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		lo := i * len(vals) / n
		hi := (i + 1) * len(vals) / n
		out[i] = agg(vals[lo:hi])
	}
	return out
}

func maxOf(v []float64) float64 {
	m := 0.0
	for _, x := range v {
		if x > m {
			m = x
		}
	}
	return m
}

func minOf(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	m := v[0]
	for _, x := range v[1:] {
		if x < m {
			m = x
		}
	}
	return m
}

func meanOf(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

// countOf is "1 connection" or "1,234 connections": a count with its noun,
// plural unless the count is one.
func countOf[T int | int64](n T, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmtInt(int64(n)) + " " + noun + "s"
}
