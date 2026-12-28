package compare

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// The comparison history holds targets and labels like the run history,
// which is written 0600: so is this file.
func TestStoreFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes")
	}
	p := filepath.Join(t.TempDir(), "comparisons.json")
	s, err := OpenStore(p, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(models.Comparison{ID: "c1"}); err != nil {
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
