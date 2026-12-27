package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

// historyKeep is how many runs brench run --history keeps in its file, like
// brench serve's default --max-history.
const historyKeep = 1000

// runHistory is brench run --history FILE: the runs read before the run
// (for the trend finding) and where this run is added afterwards.
type runHistory struct {
	path string
	runs []models.FinalResult
}

// loadRunHistory reads --history before the run, so a broken file fails in
// seconds; a file that does not exist yet is the first run's.
func loadRunHistory(o runOptions) (*runHistory, error) {
	if o.historyPath == "" {
		return nil, nil
	}
	h := &runHistory{path: o.historyPath}
	if _, err := os.Stat(o.historyPath); errors.Is(err, fs.ErrNotExist) {
		return h, nil
	}
	st, err := store.NewFileStore(o.historyPath, historyKeep)
	if err != nil {
		return nil, usagef("--history %s: %v (it must be a history file written by brench run --history, brench serve or brench mcp)", o.historyPath, err)
	}
	h.runs = store.All(st)
	return h, nil
}

// earlier is the history the reports read (nil without --history).
func (h *runHistory) earlier() []models.FinalResult {
	if h == nil {
		return nil
	}
	return h.runs
}

// save adds safe (already redacted) to the history file through
// internal/store: the same format, lock and merge as brench serve, so a
// serve or mcp sharing the file keeps its runs. A run that never started is
// not added.
func (a *App) saveHistory(h *runHistory, safe models.FinalResult) int {
	if h == nil {
		return ExitOK
	}
	if safe.Test.ID == "" {
		return ExitOK
	}
	st, err := store.NewFileStore(h.path, historyKeep)
	if err == nil {
		err = st.Save(safe)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", writeErr("--history", h.path, err))
		return ExitRunFailed
	}
	return ExitOK
}
