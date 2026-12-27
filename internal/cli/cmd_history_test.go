package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
	"github.com/samanx10/brench/internal/tui"
)

// trendRun is a completed run on day d (from 10 Dec 2026) with p99 = 2p and
// n per-second windows scattered +-2% around the same values.
func trendRun(id string, d int, p float64, n int) models.FinalResult {
	r := models.FinalResult{SchemaVersion: 2,
		Latency:    models.LatencyStats{P50: p, P95: 1.5 * p, P99: 2 * p},
		Throughput: 100,
		Metrics:    models.MetricsSnapshot{TotalRequests: 10000},
	}
	r.Test.ID = id
	r.Test.Status = models.StatusCompleted
	r.Test.CreatedAt = time.Date(2026, 12, 10+d, 9, 0, 0, 0, time.UTC)
	r.Test.Config = models.TestConfig{Name: "api", Method: "GET", URL: "http://user:pw@127.0.0.1:1/api", Workers: 10, DurationSeconds: 10}
	for i := 0; i < n; i++ {
		j := 1 + float64(i%5-2)*0.01
		r.Intervals = append(r.Intervals, models.IntervalStat{T: float64(i + 1), Requests: 1000, RPS: 100 * j,
			P50Ms: p * j, P95Ms: 1.5 * p * j, P99Ms: 2 * p * j})
	}
	return r
}

func writeTrendHistory(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runs.json")
	st, err := store.NewFileStore(path, 1000)
	if err != nil {
		t.Fatal(err)
	}
	odd := trendRun("other-01", 2, 40, 10)
	odd.Test.Config.Workers = 50
	other := trendRun("else-001", 0, 1, 10)
	other.Test.Config.URL, other.Test.Config.Name = "http://127.0.0.1:2/", ""
	for _, r := range []models.FinalResult{trendRun("run-0001", 0, 10, 10), trendRun("run-0002", 1, 10, 10), odd,
		trendRun("run-0003", 3, 10.5, 10), trendRun("run-0004", 4, 11, 10), trendRun("run-0005", 5, 13.2, 10), other} {
		if err := st.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func historyRun(t *testing.T, env map[string]string, args ...string) (string, string, int) {
	t.Helper()
	a, out, errb, _ := testApp(t)
	a.getenv = func(k string) string { return env[k] }
	if env["TTY"] != "" {
		a.isTTY = func(io.Writer) bool { return true }
	}
	code := a.Main(args)
	return out.String(), errb.String(), code
}

// The terminal view: table, sparkline, the reading, the other-load row; and
// the same at 50 columns without a line the terminal would break.
func TestHistoryTrendTextGolden(t *testing.T) {
	path := writeTrendHistory(t)
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{{"history-trend-plain.txt", nil}, {"history-trend-50.txt", map[string]string{"TTY": "1", "COLUMNS": "51", "NO_COLOR": "1"}}} {
		out, errs, code := historyRun(t, tc.env, "history", "trend", "http://127.0.0.1:1/api", "--store-path", path)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errs)
		}
		if strings.Contains(out, "\x1b[") || strings.Contains(out, "pw") {
			t.Fatalf("escape codes or credentials in %q", out)
		}
		if tc.env != nil {
			for _, l := range strings.Split(out, "\n") {
				if tui.VisibleWidth(l) > 50 && strings.Contains(strings.TrimSpace(l), " ") {
					t.Errorf("line of %d columns at 50: %q", tui.VisibleWidth(l), l)
				}
			}
		}
		got := strings.ReplaceAll(out, path, "RUNS.json")
		name := filepath.Join("testdata", tc.name)
		if *updateGolden {
			_ = os.WriteFile(name, []byte(got), 0o644)
			continue
		}
		want, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("%v (run with -update)", err)
		}
		if got != string(want) {
			t.Errorf("%s changed:\n%s\nwant:\n%s", tc.name, got, want)
		}
	}
}

func TestHistoryTrendOutputs(t *testing.T) {
	path := writeTrendHistory(t)
	out, errs, code := historyRun(t, nil, "history", "trend", "--name", "api", "-o", "json", "--store-path", path)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var tr struct {
		Kind, Target, Metric, Reading string
		Points                        []struct{ ID string }
		Streak                        int
	}
	if err := json.Unmarshal([]byte(out), &tr); err != nil {
		t.Fatal(err)
	}
	if tr.Kind != "brench.trend" || tr.Target != "GET http://redacted@127.0.0.1:1/api" || len(tr.Points) != 6 || tr.Streak != 3 {
		t.Fatalf("json %+v", tr)
	}
	out, _, _ = historyRun(t, nil, "history", "trend", "http://127.0.0.1:1/api", "--metric", "rps", "-o", "csv", "--last", "3", "--store-path", path)
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 4 || !strings.HasPrefix(lines[0], "id,createdAt,") || !strings.Contains(lines[3], ",rps,") {
		t.Fatalf("csv:\n%s", out)
	}
	out, _, _ = historyRun(t, nil, "history", "trend", "http://127.0.0.1:1/api", "-o", "md", "--store-path", path)
	if !strings.Contains(out, "### p99 trend") || !strings.Contains(out, "| 3 |") || !strings.Contains(out, "other load: closed loop, 50 workers, 10s") {
		t.Fatalf("md:\n%s", out)
	}
	// no target: the targets are listed
	out, _, code = historyRun(t, nil, "history", "trend", "--store-path", path)
	if code != 0 || !strings.Contains(out, "Targets in the history") || !strings.Contains(out, "GET http://127.0.0.1:2/") || !strings.Contains(out, "(2 load shapes)") {
		t.Fatalf("targets (%d):\n%s", code, out)
	}
	// STORE_PATH is the default
	if _, errs, code := historyRun(t, map[string]string{"STORE_PATH": path}, "history", "trend", "http://127.0.0.1:2/"); code != 0 {
		t.Fatalf("STORE_PATH: %d %s", code, errs)
	}
}

func TestHistoryTrendErrors(t *testing.T) {
	path := writeTrendHistory(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"history", "trend", "--metric", "p42", "--store-path", path}, "unknown metric"},
		{[]string{"history", "trend", "-o", "xml", "--store-path", path}, "-o must be"},
		{[]string{"history", "trend", "--last", "0", "--store-path", path}, "--last must be"},
		{[]string{"history", "trend", "http://x/", "--name", "n", "--store-path", path}, "not both"},
		{[]string{"history", "trend", "http://nope/", "--store-path", path}, "no completed runs match"},
		{[]string{"history", "lsit"}, "unknown subcommand"},
	} {
		_, errs, code := historyRun(t, nil, tc.args...)
		if code != ExitUsage || !strings.Contains(errs, tc.want) {
			t.Errorf("%v: exit %d, %q; want %q", tc.args, code, errs, tc.want)
		}
	}
	if out, _, code := historyRun(t, nil, "history", "--help"); code != 0 || !strings.Contains(out+fmt.Sprint(), "brench history trend") {
		t.Errorf("help: %d %q", code, out)
	}
}
