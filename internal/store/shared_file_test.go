package store

import (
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
