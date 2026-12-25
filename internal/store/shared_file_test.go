package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// brench serve keeps one store open; brench mcp saves into the same file.
// serve's next save rewrote the file from memory and erased the MCP run.
func TestStoresSharingAFileKeepEachOthersRuns(t *testing.T) {
	p := filepath.Join(t.TempDir(), "runs.json")
	serve, _ := NewFileStore(p, 1000)
	mcp, _ := NewFileStore(p, 1000)
	now := time.Now()
	if err := mcp.Save(models.FinalResult{Test: models.Test{ID: "from-mcp", CreatedAt: now}}); err != nil {
		t.Fatal(err)
	}
	if err := serve.Save(models.FinalResult{Test: models.Test{ID: "from-serve", CreatedAt: now.Add(time.Second)}}); err != nil {
		t.Fatal(err)
	}
	reread, _ := NewFileStore(p, 1000)
	if _, ok := reread.Get("from-mcp"); !ok {
		t.Fatalf("run saved by another writer erased (file has %d runs)", reread.Count())
	}
	if _, ok := reread.Get("from-serve"); !ok {
		t.Fatal("own run missing")
	}
	// A run this store deleted is not merged back from the file.
	if err := serve.Delete("from-mcp"); err != nil {
		t.Fatal(err)
	}
	if err := serve.Save(models.FinalResult{Test: models.Test{ID: "third", CreatedAt: now.Add(2 * time.Second)}}); err != nil {
		t.Fatal(err)
	}
	reread, _ = NewFileStore(p, 1000)
	if _, ok := reread.Get("from-mcp"); ok || reread.Count() != 2 {
		t.Fatalf("deleted run came back: %d runs", reread.Count())
	}
}

// Two writers saving at the same moment (serve and mcp in two processes,
// here two stores) keep every run: the lock file covers read-merge-rename.
func TestConcurrentWritersKeepEveryRun(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "runs.json")
	a, _ := NewFileStore(p, 1000)
	b, _ := NewFileStore(p, 1000)
	now := time.Now()
	done := make(chan error, 2)
	for k, st := range []*FileStore{a, b} {
		go func() {
			for i := range 40 {
				if err := st.Save(models.FinalResult{Test: models.Test{ID: fmt.Sprintf("w%d-%d", k, i), CreatedAt: now.Add(time.Duration(i) * time.Millisecond)}}); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	reread, _ := NewFileStore(p, 1000)
	if n := reread.Count(); n != 80 {
		t.Fatalf("file holds %d of 80 runs", n)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
		t.Fatalf("temp files left: %v", left)
	}
	if _, err := os.Stat(p + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("lock file left: %v", err)
	}
}
