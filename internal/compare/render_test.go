package compare

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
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

// A vs interrupted during round 1 of B: A has one round, B has none and sent
// no requests. The report must say which round is partial and must not show
// B's merged metrics (an error rate of 100% for zero requests) as measured.
func TestInterruptedFirstRoundShowsPartialAndNA(t *testing.T) {
	a := sideFrom("fast", []float64{2}, []float64{900}, 0)
	b := models.VsSide{Label: "slow"}
	c := sideBySide(a, b)
	c.Status = models.StatusCancelled
	if c.Winner != "" || !strings.Contains(c.Verdict, "No round finished on both sides yet") || !strings.Contains(c.Verdict, "fast (A) finished 1") {
		t.Fatalf("verdict = %q, winner %q", c.Verdict, c.Winner)
	}
	if m := metric(t, c.Metrics, "errorRate"); m.B != 100 {
		t.Fatalf("precondition: merged errorRate of an empty side is %v, want the 100 the JSON carries", m.B)
	}
	var txt bytes.Buffer
	RenderText(&txt, c, TextOptions{Interrupted: true})
	out := txt.String()
	if testing.Verbose() {
		t.Log("\n" + out)
	}
	for _, want := range []string{"partial: A only", "n/a"} {
		if !strings.Contains(out, want) {
			t.Errorf("text report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "100.00%") || strings.Contains(out, "No finished rounds yet") {
		t.Errorf("text report shows a measured-looking value for the empty side or the old verdict:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if len([]rune(line)) > 80 {
			t.Errorf("line over 80 columns: %q", line)
		}
		if strings.HasPrefix(strings.TrimSpace(line), "errorRate") || strings.HasPrefix(strings.TrimSpace(line), "error rate") {
			if !strings.Contains(line, "n/a") {
				t.Errorf("error-rate row for the empty side is not n/a: %q", line)
			}
		}
	}
	var md bytes.Buffer
	if err := WriteMarkdown(&md, c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md.String(), "(partial: A only)") || strings.Contains(md.String(), "100.00%") {
		t.Errorf("markdown does not mark the partial round or shows 100%% for the empty side:\n%s", md.String())
	}

	// Default labels are the letters themselves: no "A (A)".
	if _, v := Verdict(sideFrom("A", []float64{2}, []float64{900}, 0), models.VsSide{Label: "B"}, nil, 0.05); v != "No round finished on both sides yet: A finished 1, B none, so nothing is compared." {
		t.Errorf("verdict with default labels = %q", v)
	}

	// A full comparison has no partial marker and no n/a values.
	full := sideBySide(sideFrom("a", []float64{1, 1, 1}, []float64{1, 1, 1}, 0), sideFrom("b", []float64{1, 1, 1}, []float64{1, 1, 1}, 0))
	txt.Reset()
	RenderText(&txt, full, TextOptions{})
	if strings.Contains(txt.String(), "partial") {
		t.Errorf("complete comparison marked partial:\n%s", txt.String())
	}
}
