package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedBuffer is a bytes.Buffer safe to read while a run writes to it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	end := time.Now().Add(60 * time.Second)
	for !cond() {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// --watch runs, reruns when the config changes with the change against the
// previous run, and stops cleanly on Ctrl-C.
func TestWatchRerunsOnChange(t *testing.T) {
	srv := target(t)
	oldPoll, oldSettle := watchPoll, watchSettle
	watchPoll, watchSettle = 20*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { watchPoll, watchSettle = oldPoll, oldSettle })

	cfg := filepath.Join(t.TempDir(), "bench.yaml")
	write := func(workers string) {
		if err := os.WriteFile(cfg, []byte("url: "+srv.URL+"/\ndurationSeconds: 1\nworkers: "+workers+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("1")
	a, _, _, interrupt := testApp(t)
	out, errb := &lockedBuffer{}, &lockedBuffer{}
	a.stdout, a.stderr = out, errb
	done := make(chan int, 1)
	go func() { done <- a.Main([]string{"run", "-f", cfg, "--allow-private", "--watch"}) }()

	waitFor(t, "run 1", func() bool { return strings.Contains(errb.String(), "watch: run 1 done") })
	if !strings.Contains(errb.String(), "Watching "+cfg) {
		t.Errorf("watch line: %s", errb)
	}
	// a coarse clock can give the new file the same mtime: change the size too
	write("2  ")
	_ = os.Chtimes(cfg, time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	waitFor(t, "run 2", func() bool { return strings.Contains(errb.String(), "watch: run 2 done") })
	interrupt()
	select {
	case code := <-done:
		if code != ExitOK {
			t.Errorf("exit %d", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("watch did not stop on Ctrl-C")
	}
	o := out.String()
	if strings.Count(o, "brench: GET") != 2 || !strings.Contains(o, "change vs run ") || !strings.Contains(o, "p99") {
		t.Errorf("stdout:\n%s", o)
	}
	// the edit changed the load (1 worker, then 2): the change says so
	if !strings.Contains(o, "note: The baseline used different load") || !strings.Contains(o, "2 workers") {
		t.Errorf("no load-change note:\n%s", o)
	}
	if e := errb.String(); !strings.Contains(e, "bench.yaml changed, running again") || !strings.Contains(e, "watch: stopped") {
		t.Errorf("stderr:\n%s", e)
	}
}

func TestWatchNeedsSomethingToWatch(t *testing.T) {
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "http://127.0.0.1:1/", "--watch"}); code != ExitUsage || !strings.Contains(errb.String(), "nothing to watch") {
		t.Fatalf("%d %s", code, errb)
	}
}

func TestWatchSnapshotSkipsOutputs(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	for _, f := range []string{"a.go", "out.json", filepath.Join(".git", "HEAD")} {
		_ = os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600)
	}
	abs, _ := filepath.Abs(filepath.Join(dir, "out.json"))
	ws := watchSet{roots: []string{dir}, exclude: map[string]bool{abs: true}}
	snap := ws.snapshot()
	if len(snap) != 1 {
		t.Fatalf("snapshot = %v", snap)
	}
	_ = os.WriteFile(filepath.Join(dir, "b.go"), []byte("y"), 0o600)
	if ch := changed(snap, ws.snapshot()); len(ch) != 1 || !strings.HasSuffix(ch[0], "b.go") {
		t.Fatalf("changed = %v", ch)
	}
}

// --watch reruns when anything the run reads changes: the env file, the
// data file of a step, TLS files, as well as the config.
func TestWatchTargetsCoverWhatTheRunReads(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeTestFiles(t, dir, map[string]string{
		"run.yaml":  "url: https://a.example/{{.Data.id}}\ndata: {file: top.csv}\ntls: {caFile: ca.pem}\nscenario:\n  steps:\n    - url: https://a.example/s/{{.Data.n}}\n      data: {file: step.csv}\n",
		"top.csv":   "id\n1\n",
		"step.csv":  "n\n1\n",
		"ca.pem":    "x",
		"stage.env": "A=1\n",
	})
	a, _, _, _ := testApp(t)
	ws, err := a.watchTargets(loopOptions{}, []string{"-f", "run.yaml", "--env-file", "stage.env"})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ws.roots, " ")
	for _, want := range []string{"run.yaml", "stage.env", "top.csv", "step.csv", "ca.pem"} {
		if !strings.Contains(got, want) {
			t.Errorf("--watch does not watch %s: %s", want, got)
		}
	}
}
