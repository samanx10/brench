package tui

import (
	"strings"
	"testing"
)

func TestRowsCountsWrappedLines(t *testing.T) {
	cases := []struct {
		frame string
		cols  int
		want  int
	}{
		{"a\nb\nc", 80, 3},
		{"a\nb\nc", 0, 3}, // unknown width: one row per line
		{strings.Repeat("x", 80), 80, 1},
		{strings.Repeat("x", 81), 80, 2},
		{strings.Repeat("x", 120) + "\n\n" + strings.Repeat("y", 50), 50, 3 + 1 + 1},
		{"\x1b[1m" + strings.Repeat("x", 60) + "\x1b[0m", 60, 1}, // colour codes take no columns
	}
	for _, c := range cases {
		if got := rows(c.frame, c.cols); got != c.want {
			t.Errorf("rows(%q, %d) = %d, want %d", c.frame, c.cols, got, c.want)
		}
	}
}
