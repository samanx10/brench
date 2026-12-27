package compare

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files in testdata/")

func widthFixture(t *testing.T) models.Comparison {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "render", "testdata", "vs-node-rust.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c models.Comparison
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	c.A.Label, c.B.Label = "baseline-main", "candidate-pr42"
	return c
}

// The metric table lines up at 80 and 120 columns: every column of every row
// starts where its header does, counted in runes, and no line is wider than
// the terminal.
func TestRenderTextWidthGolden(t *testing.T) {
	c := widthFixture(t)
	for _, width := range []int{80, 120} {
		var buf bytes.Buffer
		RenderText(&buf, c, TextOptions{Width: width})
		got := buf.String()
		name := filepath.Join("testdata", fmt.Sprintf("vs-text-%d.txt", width))
		if *updateGolden {
			if err := os.WriteFile(name, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("%v (run go test ./internal/compare -run WidthGolden -update)", err)
		}
		if got != string(want) {
			t.Errorf("%s differs from golden:\n%s", name, got)
		}
		lines := strings.Split(got, "\n")
		var header string
		for _, l := range lines {
			if n := runeLen(l); n > width {
				t.Errorf("width %d: line is %d wide: %q", width, n, l)
			}
			if strings.HasPrefix(l, "  metric ") {
				header = l
			}
		}
		if header == "" {
			t.Fatalf("no metric header at width %d", width)
		}
		// Right-aligned columns end where the header label ends.
		hr := []rune(header)
		ends := []int{}
		for _, lbl := range []string{"B/A", "95% CI", " p "} {
			i := strings.Index(header, lbl)
			ends = append(ends, runeLen(header[:i])+runeLen(strings.TrimRight(lbl, " ")))
		}
		for _, l := range lines {
			if !strings.HasPrefix(l, "  p50 ") && !strings.HasPrefix(l, "  throughput ") {
				continue
			}
			r := []rune(l)
			for _, e := range ends {
				if e >= len(r) || r[e-1] == ' ' || r[e] != ' ' {
					t.Errorf("width %d: column ending at %d misaligned with header\n%s\n%s", width, e, string(hr), l)
				}
			}
		}
		if width == 120 && !strings.Contains(header, "candidate-pr42") {
			t.Errorf("120 columns should fit the full label: %q", header)
		}
	}
}

// At 60 columns the table drops the 95% CI and p columns and says so, and
// no line is wider than the terminal.
func TestRenderTextNarrowGolden(t *testing.T) {
	c := widthFixture(t)
	var buf bytes.Buffer
	RenderText(&buf, c, TextOptions{Width: 59})
	got := buf.String()
	name := filepath.Join("testdata", "vs-text-60.txt")
	if *updateGolden {
		if err := os.WriteFile(name, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/compare -run NarrowGolden -update)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs from golden:\n%s", name, got)
	}
	for _, l := range strings.Split(got, "\n") {
		if n := runeLen(l); n > 59 {
			t.Errorf("line is %d wide: %q", n, l)
		}
	}
	if strings.Contains(got, "95% CI  ") || !strings.Contains(got, "need 76 columns") {
		t.Errorf("narrow table should leave out the CI column and say so:\n%s", got)
	}
}

// Short labels name the ratio column ("pr/main") instead of B/A.
func TestRatioColumnNamesShortLabels(t *testing.T) {
	c := widthFixture(t)
	c.A.Label, c.B.Label = "main", "pr"
	var buf bytes.Buffer
	RenderText(&buf, c, TextOptions{Width: 100})
	out := buf.String()
	if !strings.Contains(out, " pr/main ") || !strings.Contains(out, "pr/main is the median") || !strings.Contains(out, "In short: ") || !strings.Contains(out, "  id ") {
		t.Fatalf("render:\n%s", out)
	}
}
