package cli

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListenAdviceBusyPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_, err = net.Listen("tcp", ln.Addr().String())
	if err == nil {
		t.Skip("this OS let two listeners share a port")
	}
	if got := listenAdvice(err, port, "--port N"); !strings.Contains(got, "already in use") || !strings.Contains(got, "--port N") {
		t.Fatalf("busy port advice: %s", got)
	}
	_, err = net.Listen("tcp", "127.0.0.1:99999")
	if got := listenAdvice(err, "99999", "--port N"); !strings.Contains(got, "not a valid port") {
		t.Fatalf("bad port advice: %s", got)
	}
}

// TestWriteOutputCreatesParentDirs: --json out/new/dir/run.json works without
// creating the directories first.
func TestWriteOutputCreatesParentDirs(t *testing.T) {
	a := New(BuildInfo{}, io.Discard, io.Discard)
	p := filepath.Join(t.TempDir(), "a", "b", "run.json")
	if err := a.writeOutput(p, func(w io.Writer) error { _, err := io.WriteString(w, "{}"); return err }); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "{}" {
		t.Fatalf("read back %q %v", b, err)
	}
}
