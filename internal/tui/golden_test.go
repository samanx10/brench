package tui

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata/")

// golden compares got with testdata/name, or rewrites it with -update.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/tui -update)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from golden file (run with -update to accept)\n--- got ---\n%s", name, got)
	}
}

// checkWidth fails when any line is wider than w columns.
func checkWidth(t *testing.T, name, frame string, w int) {
	t.Helper()
	for i, l := range strings.Split(frame, "\n") {
		if n := visible(l); n > w {
			t.Errorf("%s line %d is %d columns (max %d): %q", name, i+1, n, w, StripANSI(l))
		}
	}
}
