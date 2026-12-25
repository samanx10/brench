package server

import (
	"bytes"
	"strings"
	"testing"
)

// A run with worker stages draws the scheduled workers beside in flight;
// any other run does not mention them.
func TestRenderReportWorkerStages(t *testing.T) {
	fr := loadFixture(t)
	if len(fr.Intervals) == 0 {
		t.Skip("fixture has no intervals")
	}
	var plain bytes.Buffer
	if err := RenderReport(&plain, fr); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain.String(), "workers scheduled") {
		t.Error("a run without worker stages shows the workers legend")
	}
	for i := range fr.Intervals {
		fr.Intervals[i].Workers = float64(i%4) + 0.5
	}
	var staged bytes.Buffer
	if err := RenderReport(&staged, fr); err != nil {
		t.Fatal(err)
	}
	out := staged.String()
	for _, want := range []string{"workers scheduled", "scheduled workers per second", "workers 0.5"} {
		if !strings.Contains(out, want) {
			t.Errorf("staged report is missing %q", want)
		}
	}
}
