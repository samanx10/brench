//go:build !windows

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// The default --exec log lived in /tmp/brench-exec, created 0755 with
// 0644 logs: another user of the machine could read a server's output, or
// make the directory first and plant a symlink that the next run truncates.
func TestExecLogDirPrivate(t *testing.T) {
	base := t.TempDir()

	own := filepath.Join(base, "own")
	if got := privateTempDir(own); got != own {
		t.Errorf("new dir: %s, want %s", got, own)
	}
	if fi, _ := os.Stat(own); fi.Mode().Perm() != 0o700 {
		t.Errorf("new dir mode %v, want 0700", fi.Mode().Perm())
	}

	older := filepath.Join(base, "older")
	if err := os.Mkdir(older, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := privateTempDir(older); got != older {
		t.Errorf("an older brench's dir: %s, want %s", got, older)
	}
	if fi, _ := os.Stat(older); fi.Mode().Perm() != 0o700 {
		t.Errorf("older dir mode %v, want 0700", fi.Mode().Perm())
	}

	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o777); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(open, 0o777) // past the umask
	if got := privateTempDir(open); got == open || filepath.Dir(got) != base {
		t.Errorf("world-writable dir used: %s", got)
	}

	link := filepath.Join(base, "link")
	if err := os.Symlink(own, link); err != nil {
		t.Fatal(err)
	}
	if got := privateTempDir(link); got == link || got == own {
		t.Errorf("symlinked dir used: %s", got)
	}
}

// The log itself is readable by this user only.
func TestExecLogFileMode(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a process")
	}
	p := filepath.Join(t.TempDir(), "s.log")
	proc, err := startExec(helperCommand(), p)
	if err != nil {
		t.Fatal(err)
	}
	proc.stop()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("log mode %v, want 0600", fi.Mode().Perm())
	}
}
