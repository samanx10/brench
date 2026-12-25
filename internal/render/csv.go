package render

import (
	"encoding/csv"
	"errors"
	"io"
	"strconv"

	"github.com/samanx10/brench/internal/models"
)

// CSV tables a run can be exported as.
const (
	CSVWindows = "windows" // one row per measured second (FinalResult.intervals)
	CSVSteps   = "steps"   // one row per scenario step (FinalResult.steps)
)

// CSVTables lists the accepted table names, the default first.
var CSVTables = []string{CSVWindows, CSVSteps}

// ErrNoCSVData is returned when a run has no rows for the table asked for
// (a schema-1 run has no windows; a single-URL run has no steps).
var ErrNoCSVData = errors.New("this result has no rows for that table")

// WindowsCSVHeader is the header row of WindowsCSV. Times are milliseconds,
// t_s is the window end in seconds since the measured window began, and
// throughput_per_s is in the run's unit (req/s, msg/s, calls/s, ...).
var WindowsCSVHeader = []string{"t_s", "requests", "throughput_per_s", "ok", "failed", "p50_ms", "p95_ms", "p99_ms", "max_ms", "in_flight", "dropped"}

// WindowsCSVWorkersColumn is appended to WindowsCSVHeader for a run with
// worker stages: the average number of closed-loop workers scheduled in
// the window (IntervalStat.Workers). Other runs keep the 11 columns.
const WindowsCSVWorkersColumn = "workers"

// HasWorkerWindows reports whether any window carries a scheduled worker
// count (a run with worker stages).
func HasWorkerWindows(r models.FinalResult) bool {
	for _, x := range r.Intervals {
		if x.Workers > 0 {
			return true
		}
	}
	return false
}

// StepsCSVHeader is the header row of StepsCSV.
var StepsCSVHeader = []string{"step", "requests", "failed", "skipped", "min_ms", "avg_ms", "p50_ms", "p90_ms", "p95_ms", "p99_ms", "p999_ms", "max_ms"}

func csvFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
func csvInt(v int64) string     { return strconv.FormatInt(v, 10) }

// WindowsCSV writes the run's per-second windows as CSV (RFC 4180, header
// first). Values are not rounded beyond what the report stores.
func WindowsCSV(w io.Writer, r models.FinalResult) error {
	if len(r.Intervals) == 0 {
		return ErrNoCSVData
	}
	cw := csv.NewWriter(w)
	workers := HasWorkerWindows(r)
	header := WindowsCSVHeader
	if workers {
		header = append(append([]string(nil), WindowsCSVHeader...), WindowsCSVWorkersColumn)
	}
	_ = cw.Write(header)
	for _, x := range r.Intervals {
		row := []string{csvFloat(x.T), csvInt(x.Requests), csvFloat(x.RPS), csvInt(x.OK), csvInt(x.Failed),
			csvFloat(x.P50Ms), csvFloat(x.P95Ms), csvFloat(x.P99Ms), csvFloat(x.MaxMs), csvInt(x.InFlight), csvInt(x.Dropped)}
		if workers {
			row = append(row, csvFloat(x.Workers))
		}
		_ = cw.Write(row)
	}
	cw.Flush()
	return cw.Error()
}

// StepsCSV writes the run's per-step stats as CSV. Step names are user
// text; encoding/csv quotes them, and a leading =, +, - or @ is prefixed
// with ' so a spreadsheet does not run it as a formula.
func StepsCSV(w io.Writer, r models.FinalResult) error {
	if len(r.Steps) == 0 {
		return ErrNoCSVData
	}
	cw := csv.NewWriter(w)
	_ = cw.Write(StepsCSVHeader)
	for _, s := range r.Steps {
		l := s.Latency
		_ = cw.Write([]string{csvText(s.Name), csvInt(s.Requests), csvInt(s.Failed), csvInt(s.Skipped),
			csvFloat(l.Min), csvFloat(l.Avg), csvFloat(l.P50), csvFloat(l.P90), csvFloat(l.P95), csvFloat(l.P99), csvFloat(l.P999), csvFloat(l.Max)})
	}
	cw.Flush()
	return cw.Error()
}

// RunCSV writes one table (CSVWindows or CSVSteps; "" means windows).
func RunCSV(w io.Writer, r models.FinalResult, table string) error {
	switch table {
	case "", CSVWindows:
		return WindowsCSV(w, r)
	case CSVSteps:
		return StepsCSV(w, r)
	}
	return errors.New("unknown CSV table " + strconv.Quote(table) + ": use windows or steps")
}

func csvText(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-' || s[0] == '@' || s[0] == '\t' || s[0] == '\r') {
		return "'" + s
	}
	return s
}
