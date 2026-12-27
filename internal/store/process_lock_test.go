package store

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// TestHelperWriterProcess is not a test: TestSeparateProcessesKeepEveryRun
// runs the test binary with BRENCH_STORE_WRITER set to make it a second
// writer process.
func TestHelperWriterProcess(t *testing.T) {
	p := os.Getenv("BRENCH_STORE_WRITER")
	if p == "" {
		t.Skip("helper process only")
	}
	n, _ := strconv.Atoi(os.Getenv("BRENCH_STORE_WRITES"))
	// Start together: say ready, then wait for the parent's go.
	if err := os.WriteFile(p+".ready", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !waitFile(p+".go", time.Minute) {
		t.Fatal("no go from the parent")
	}
	st, err := NewFileStore(p, 1000)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range n {
		if err := st.Save(models.FinalResult{Test: models.Test{ID: fmt.Sprintf("child-%d", i), CreatedAt: now.Add(time.Duration(i) * time.Millisecond)}}); err != nil {
			t.Fatal(err)
		}
	}
}

// Two real processes (brench serve and brench mcp) saving into one history
// at the same time keep every run: the lock file covers the read, merge and
// rename across processes, not only across stores in one process.
func TestSeparateProcessesKeepEveryRun(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a process")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "runs.json")
	const n = 50
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperWriterProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "BRENCH_STORE_WRITER="+p, "BRENCH_STORE_WRITES="+strconv.Itoa(n))
	out := make(chan error, 1)
	go func() {
		b, err := cmd.CombinedOutput()
		if err != nil {
			err = fmt.Errorf("%v: %s", err, b)
		}
		out <- err
	}()
	// Start together: both processes save from the moment the child is up
	// (a fixed wait would only measure how fast the runner starts a process).
	if !waitFile(p+".ready", time.Minute) {
		t.Fatal("the writer process did not start")
	}
	if err := os.WriteFile(p+".go", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := NewFileStore(p, 1000)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range n {
		if err := st.Save(models.FinalResult{Test: models.Test{ID: fmt.Sprintf("parent-%d", i), CreatedAt: now.Add(time.Duration(i) * time.Millisecond)}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-out; err != nil {
		t.Fatal(err)
	}
	reread, _ := NewFileStore(p, 1000)
	if got := reread.Count(); got != 2*n {
		t.Fatalf("file holds %d of %d runs", got, 2*n)
	}
	if _, err := os.Stat(p + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("lock file left: %v", err)
	}
}

// waitFile waits up to d for path to exist.
func waitFile(path string, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

// Another writer's save that leaves the file the same size with the same
// modification time (two saves inside one Windows clock tick, IDs of the
// same length) was taken for "unchanged", and the next save erased it.
func TestSameSizeSameTimeChangeIsMerged(t *testing.T) {
	p := filepath.Join(t.TempDir(), "runs.json")
	now := time.Now().Truncate(time.Second)
	w, _ := NewFileStore(p, 1000)
	if err := w.Save(models.FinalResult{Test: models.Test{ID: "run-aaaa", CreatedAt: now}}); err != nil {
		t.Fatal(err)
	}
	a, _ := NewFileStore(p, 1000)
	fi, _ := os.Stat(p)
	old, _ := os.ReadFile(p)
	// The other process replaces run-aaaa by run-bbbb: same bytes count.
	b, _ := os.ReadFile(p)
	b = []byte(strings.Replace(string(b), "run-aaaa", "run-bbbb", 1))
	if len(b) != len(old) {
		t.Fatal("test setup: sizes differ")
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := a.Save(models.FinalResult{Test: models.Test{ID: "run-cccc", CreatedAt: now.Add(time.Second)}}); err != nil {
		t.Fatal(err)
	}
	reread, _ := NewFileStore(p, 1000)
	if _, ok := reread.Get("run-bbbb"); !ok {
		t.Fatalf("the other writer's run was erased (%d runs)", reread.Count())
	}
}
