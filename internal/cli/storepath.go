package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// One default history for every command: brench run (and curl, ws, grpc,
// run --agents) adds each run to it, brench serve shows it in History, brench
// mcp saves into it, and history, last, again and diff read it.
//
//  1. STORE_PATH, when set (--store-path / --history beat it where a command
//     has them).
//  2. data/runs.json in the current folder when it exists: brench serve's
//     default before Sprint 16, kept so its runs are not orphaned (with a
//     one-line note in serve and history).
//  3. <user config dir>/brench/runs.json (brench mcp's default before, so
//     its runs are already there): %AppData%\brench on Windows,
//     ~/Library/Application Support/brench on macOS, $XDG_CONFIG_HOME or
//     ~/.config/brench elsewhere.

// legacyStorePath is brench serve's default before Sprint 16.
var legacyStorePath = filepath.Join("data", "runs.json")

// userConfigDir is os.UserConfigDir; tests replace it so they never touch
// the real one.
var userConfigDir = os.UserConfigDir

// storeChoice is the default history file and why it was picked.
type storeChoice struct {
	Path    string
	Legacy  bool // data/runs.json in the current folder
	FromEnv bool // STORE_PATH
}

// defaultStore picks the default history file; Path is "" when there is
// none (no STORE_PATH and no user config dir).
func (a *App) defaultStore() storeChoice {
	if p := a.getenv("STORE_PATH"); p != "" {
		return storeChoice{Path: p, FromEnv: true}
	}
	if st, err := os.Stat(legacyStorePath); err == nil && !st.IsDir() {
		return storeChoice{Path: legacyStorePath, Legacy: true}
	}
	return storeChoice{Path: userStorePath()}
}

// userStorePath is <user config dir>/brench/runs.json, or "".
func userStorePath() string {
	dir, err := userConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "brench", "runs.json")
}

// legacyNote is the one line serve and history print when the old
// cwd-relative history is in use.
func (c storeChoice) legacyNote() string {
	if !c.Legacy {
		return ""
	}
	to := userStorePath()
	if to == "" {
		return fmt.Sprintf("note: using %s in this folder (the old default history)", c.Path)
	}
	return fmt.Sprintf("note: using %s in this folder (the old default history). The default is now %s: move the file there to see these runs from any folder, or pass --store-path", c.Path, to)
}

// historyCap is how many runs a save keeps in a history file: MAX_HISTORY
// (as brench serve reads it) or 1000, so a CLI run never prunes a shared
// history below what serve keeps.
func (a *App) historyCap() int {
	if n, err := strconv.Atoi(a.getenv("MAX_HISTORY")); err == nil && n > 0 {
		return n
	}
	return historyKeep
}
