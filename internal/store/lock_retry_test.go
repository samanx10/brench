package store

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// withLockSeam runs the Windows lock rules with createLock replaced by f.
func withLockSeam(t *testing.T, f func(path string, call int) (*os.File, error)) *int {
	t.Helper()
	calls := 0
	prevCreate, prevGOOS := createLock, lockGOOS
	createLock = func(path string) (*os.File, error) {
		calls++
		return f(path, calls)
	}
	lockGOOS = "windows"
	t.Cleanup(func() { createLock, lockGOOS = prevCreate, prevGOOS })
	return &calls
}

// On Windows, another writer's lock that is being deleted answers the
// exclusive create with Access denied (then, with a handle still open, a
// sharing violation). That lock is still held: lockFile waits for it and
// takes the lock, instead of saving unlocked next to the other writer.
func TestLockWaitsForALockBeingDeleted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.json.lock")
	if err := os.WriteFile(path, nil, 0o600); err != nil { // the other writer's lock
		t.Fatal(err)
	}
	calls := withLockSeam(t, func(p string, call int) (*os.File, error) {
		switch call {
		case 1:
			return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrPermission}
		case 2:
			return nil, &fs.PathError{Op: "open", Path: p, Err: errSharingViolation}
		case 3:
			_ = os.Remove(p) // the deletion completes
		}
		return os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	})
	release := lockFile(path)
	if *calls != 3 {
		t.Fatalf("lockFile gave up after %d attempt(s): it would save without the lock", *calls)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("lock not held: %v", err)
	}
	release()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("release left the lock: %v", err)
	}
}

// The pending file can already be gone from the directory while the create
// still fails (seen in TestSeparateProcessesKeepEveryRun on Windows): Access
// denied with no lock file visible is still waited out for a moment.
func TestLockWaitsWhenThePendingLockIsNotVisible(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.json.lock")
	calls := withLockSeam(t, func(p string, call int) (*os.File, error) {
		if call <= 2 {
			return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrPermission}
		}
		return os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	})
	release := lockFile(path)
	defer release()
	if *calls != 3 {
		t.Fatalf("lockFile gave up after %d attempt(s): it would save without the lock", *calls)
	}
}

// Access denied that lasts, with no lock file, is a directory brench cannot
// write: lockFile stops waiting after deniedGrace, not lockWait, and the
// save goes ahead (and fails or not on its own).
func TestLockGivesUpSoonInAReadOnlyDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.json.lock")
	withLockSeam(t, func(p string, _ int) (*os.File, error) {
		return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrPermission}
	})
	start := time.Now()
	lockFile(path)()
	if d := time.Since(start); d < deniedGrace || d > lockWait/2 {
		t.Fatalf("gave up after %v, want about %v", d, deniedGrace)
	}
}

// A history read that fails for a moment on Windows (the other process is
// replacing the file) is retried; one that keeps failing stops the save
// instead of writing over runs this store never read.
func TestSaveRereadsOrRefusesWhenTheFileIsBusy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "runs.json")
	other, _ := NewFileStore(p, 1000)
	mine, _ := NewFileStore(p, 1000)
	if err := other.Save(models.FinalResult{Test: models.Test{ID: "other-1", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	busy := 0 // reads that fail with a sharing violation
	prevRead, prevGOOS := osReadFile, lockGOOS
	osReadFile = func(name string) ([]byte, error) {
		if busy > 0 {
			busy--
			return nil, &fs.PathError{Op: "open", Path: name, Err: errSharingViolation}
		}
		return os.ReadFile(name)
	}
	lockGOOS = "windows"
	t.Cleanup(func() { osReadFile, lockGOOS = prevRead, prevGOOS })

	busy = 3
	if err := mine.Save(models.FinalResult{Test: models.Test{ID: "mine-1", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	reread, _ := NewFileStore(p, 1000)
	if _, ok := reread.Get("other-1"); !ok || reread.Count() != 2 {
		t.Fatalf("after a busy read the save dropped the other writer's run (%d runs)", reread.Count())
	}

	busy = 1 << 30
	if err := mine.Save(models.FinalResult{Test: models.Test{ID: "mine-2", CreatedAt: time.Now()}}); err == nil {
		t.Fatal("a save that could not read the history went ahead")
	}
	busy = 0
	if reread, _ := NewFileStore(p, 1000); reread.Count() != 2 {
		t.Fatalf("the refused save changed the file: %d runs", reread.Count())
	}
}
