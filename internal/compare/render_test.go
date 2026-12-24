package compare

import (
	"bytes"
	"strings"
	"testing"
)

func TestMarkdownEscapesLabels(t *testing.T) {
	a := sideFrom("a|b", []float64{1, 1.1, 0.9, 1.05, 0.95, 1.02}, []float64{1, 1, 1, 1, 1, 1}, 0)
	b := sideFrom("<script>", []float64{3, 3.2, 2.9, 3.1, 2.95, 3.05}, []float64{1, 1, 1, 1, 1, 1}, 0)
	c := sideBySide(a, b)
	var buf bytes.Buffer
	if err := WriteMarkdown(&buf, c); err != nil {
		t.Fatal(err)
	}
	md := buf.String()
	if strings.Contains(md, "<script>") || !strings.Contains(md, `a\|b`) {
		t.Fatalf("labels not escaped:\n%s", md)
	}
	var txt bytes.Buffer
	RenderText(&txt, c, TextOptions{})
	for _, line := range strings.Split(txt.String(), "\n") {
		if len([]rune(line)) > 80 {
			t.Errorf("line over 80 columns: %q", line)
		}
	}
	if !strings.Contains(txt.String(), "a|b is 3.0x faster than <script> at p99") {
		t.Fatalf("verdict missing:\n%s", txt.String())
	}
}
