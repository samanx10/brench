package mcp

import (
	"os"
	"runtime"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// Report files hold a run's target and settings like the run history,
// which is written 0600: so are they.
func TestReportFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes")
	}
	p, err := writeReport(t.TempDir(), models.FinalResult{Test: models.Test{ID: "mcp-1"}})
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if m := fi.Mode().Perm(); m != 0o600 {
		t.Fatalf("mode %v, want -rw-------", m)
	}
}
