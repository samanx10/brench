package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

// brench run --history adds each run to a history file (redacted, the
// store format), reads it first, and a run that continues a worsening streak
// gets the trend finding in its Markdown summary; brench history trend
// reads the same file.
func TestRunHistoryAddsRunsAndReadsTheTrend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Millisecond) // a latency well above the seeded runs'
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	url := strings.Replace(srv.URL, "http://", "http://user:pw-secret@", 1)
	dir := t.TempDir()
	hist := filepath.Join(dir, "history.json")
	args := []string{url, "-c", "1", "-d", "1s", "--allow-private", "--no-live", "-H", "Authorization: Bearer tok-secret", "--history", hist}

	a, out, errb, _ := testApp(t)
	if code := a.Main(args); code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	raw, err := os.ReadFile(hist)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "pw-secret") || strings.Contains(string(raw), "tok-secret") {
		t.Fatalf("history keeps credentials:\n%s", raw)
	}
	st, err := store.NewFileStore(hist, 1000)
	if err != nil || st.Count() != 1 {
		t.Fatalf("history: %d runs, %v", st.Count(), err)
	}

	// Replace the run by two earlier ones of the same target and load, each
	// slower than the one before but far faster than the 2 ms target.
	first := store.All(st)[0]
	_ = st.Delete(first.Test.ID)
	for i, p99 := range []float64{0.01, 0.02} {
		r := first
		r.Test.ID = "seed-" + string(rune('a'+i))
		r.Test.CreatedAt = first.Test.CreatedAt.Add(time.Duration(i-2) * time.Hour)
		r.Latency = models.LatencyStats{P50: p99 / 2, P95: p99, P99: p99, Count: 100}
		r.Intervals = nil
		if err := st.Save(r); err != nil {
			t.Fatal(err)
		}
	}

	md := filepath.Join(dir, "summary.md")
	a, out, errb, _ = testApp(t)
	if code := a.Main(append(args, "--md", md)); code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	sum, _ := os.ReadFile(md)
	if !strings.Contains(string(sum), "p99 has risen 2 runs in a row") || !strings.Contains(string(sum), "may be noise") {
		t.Fatalf("no trend finding in the summary:\n%s", sum)
	}
	st, _ = store.NewFileStore(hist, 1000)
	if st.Count() != 3 {
		t.Fatalf("history holds %d runs, want 3", st.Count())
	}

	tr, errs, code := historyRun(t, nil, "history", "trend", srv.URL, "--history", hist, "-o", "json")
	if code != 0 || !strings.Contains(tr, `"streak": 2`) {
		t.Fatalf("history trend (%d): %s %s", code, tr, errs)
	}
}

// --history is a run flag: vs and gate refuse it; a file that is not a
// history is a usage error before the run.
func TestRunHistoryUsage(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte(`{"not":"a history"}`), 0o644)
	for _, args := range [][]string{
		{"http://127.0.0.1:1/", "--allow-private", "--history", bad},
		{"vs", "http://127.0.0.1:1/", "http://127.0.0.1:2/", "--allow-private", "--history", bad},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitUsage {
			t.Errorf("%v: exit %d, want 2\n%s", args, code, errb)
		}
	}
}

// history trend --dir reads saved results (-o json and baseline files),
// skips other JSON and counts a run found twice once.
func TestHistoryTrendDir(t *testing.T) {
	dir := t.TempDir()
	for i, p := range []float64{10, 11, 12} {
		r := trendRun("dir-run-"+string(rune('a'+i)), i, p, 10)
		f, _ := os.Create(filepath.Join(dir, r.Test.ID+".json"))
		_ = WriteJSON(f, r)
		_ = f.Close()
	}
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"x"}`), 0o644)
	b, _ := os.ReadFile(filepath.Join(dir, "dir-run-c.json"))
	_ = os.WriteFile(filepath.Join(dir, "copy.json"), b, 0o644)
	out, errs, code := historyRun(t, nil, "history", "trend", "--dir", dir, "-o", "json")
	if code != 0 || !strings.Contains(out, `"streak": 2`) || strings.Count(out, `"id": "dir-run-`) != 3 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errs)
	}
	if !strings.Contains(errs, "1 JSON file(s)") {
		t.Fatalf("no skip note: %q", errs)
	}
	if _, errs, code := historyRun(t, nil, "history", "trend", "--dir", dir, "--history", "x.json"); code != ExitUsage || !strings.Contains(errs, "not both") {
		t.Fatalf("--dir with --history: %d %s", code, errs)
	}
}

// --latest trends the target of the newest completed run (the history in
// writeTrendHistory has two targets: the list would be printed without it).
func TestHistoryTrendLatest(t *testing.T) {
	path := writeTrendHistory(t)
	// the other target's run is the oldest; make it the newest
	st, _ := store.NewFileStore(path, 1000)
	r, _ := st.Get("else-001")
	r.Test.CreatedAt = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	_ = st.Save(r)
	out, errs, code := historyRun(t, nil, "history", "trend", "--history", path, "--latest", "-o", "json")
	if code != 0 || !strings.Contains(out, `"target": "GET http://127.0.0.1:2/"`) {
		t.Fatalf("exit %d\n%s\n%s", code, out, errs)
	}
	if _, errs, code := historyRun(t, nil, "history", "trend", "x", "--latest", "--history", path); code != ExitUsage || !strings.Contains(errs, "--latest") {
		t.Fatalf("--latest with TARGET: %d %s", code, errs)
	}
}

// brench report --history: the HTML, Markdown and terminal summary of a
// saved run include its trend finding; a comparison refuses the flag.
func TestReportWithHistory(t *testing.T) {
	path := writeTrendHistory(t)
	dir := t.TempDir()
	st, _ := store.NewFileStore(path, 1000)
	cur, _ := st.Get("run-0005")
	in := filepath.Join(dir, "run.json")
	f, _ := os.Create(in)
	_ = WriteJSON(f, cur)
	_ = f.Close()
	html, md := filepath.Join(dir, "r.html"), filepath.Join(dir, "r.md")
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"report", in, "--html", html, "--md", md, "--history", path}); code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	for _, p := range []string{html, md} {
		b, _ := os.ReadFile(p)
		if !strings.Contains(string(b), "p99 has risen 3 runs in a row") {
			t.Errorf("%s lacks the trend finding", p)
		}
	}
	a, out, _, _ = testApp(t)
	if code := a.Main([]string{"report", in, "--history", path}); code != ExitOK || !strings.Contains(out.String(), "runs in a row") {
		t.Errorf("terminal summary (%d) lacks the trend finding:\n%s", code, out)
	}
	a, _, _, _ = testApp(t)
	if code := a.Main([]string{"report", in, "--md", md}); code != ExitOK {
		t.Fatal(code)
	}
	if b, _ := os.ReadFile(md); strings.Contains(string(b), "runs in a row") {
		t.Error("a report without --history has a trend finding")
	}
	cmp := filepath.Join(dir, "vs.json")
	_ = os.WriteFile(cmp, []byte(`{"kind":"brench.comparison","a":{},"b":{},"metrics":[]}`), 0o644)
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"report", cmp, "--history", path}); code == ExitOK {
		t.Errorf("a comparison took --history: %s", errb)
	}
}
