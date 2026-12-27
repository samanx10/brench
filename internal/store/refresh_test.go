package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// A store sees runs another process added to its file, and stops showing
// runs another process removed (brench run adding to the history a running
// brench serve shows; brench history rm).
func TestReaderSeesOtherWritersChanges(t *testing.T) {
	p := filepath.Join(t.TempDir(), "runs.json")
	serve, err := NewFileStore(p, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := serve.Save(models.FinalResult{Test: models.Test{ID: "serve-1", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	cli, err := NewFileStore(p, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := cli.Save(models.FinalResult{Test: models.Test{ID: "cli-1", CreatedAt: time.Now().Add(time.Second)}}); err != nil {
		t.Fatal(err)
	}
	// make the change visible to a stat even on a coarse clock
	_ = os.Chtimes(p, time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	if _, ok := serve.Get("cli-1"); !ok {
		t.Fatal("serve does not see the run brench run added")
	}
	if serve.Count() != 2 {
		t.Fatalf("count = %d, want 2", serve.Count())
	}
	if err := cli.Delete("serve-1"); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(p, time.Now().Add(2*time.Minute), time.Now().Add(2*time.Minute))
	runs, total, _ := serve.List(10, 0)
	if total != 1 || runs[0].Test.ID != "cli-1" {
		t.Fatalf("after rm: %d runs, %+v", total, runs)
	}
	// and serve's next save keeps the other process's run
	if err := serve.Save(models.FinalResult{Test: models.Test{ID: "serve-2", CreatedAt: time.Now().Add(2 * time.Second)}}); err != nil {
		t.Fatal(err)
	}
	again, _ := NewFileStore(p, 100)
	if again.Count() != 2 {
		t.Fatalf("file holds %d runs, want cli-1 and serve-2", again.Count())
	}
	if _, ok := again.Get("serve-1"); ok {
		t.Fatal("the removed run came back")
	}
}
