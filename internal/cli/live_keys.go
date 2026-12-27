package cli

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/tui"
)

// Live controls in the terminal: while brench run draws its dashboard, keys
// change the load without restarting (loadtest.Engine.Control). Keys are
// read only when stdin is a terminal and the dashboard is on; --no-keys
// turns them off.

// Key actions.
const (
	keyFaster = "faster"
	keySlower = "slower"
	keyPause  = "pause" // toggles pause and resume
	keyStop   = "stop"
	keyHelp   = "help"
)

// keyHelpText is what ? shows.
const keyHelpText = "+ or ↑ load +10% · - or ↓ load -10% · space pause/resume · q stop and report · ? help"

// keyParser turns the bytes typed into actions. Arrow keys arrive as
// ESC [ A (up) and ESC [ B (down); other escape sequences are skipped.
type keyParser struct {
	esc int // 0 none, 1 after ESC, 2 after ESC [
}

func (k *keyParser) feed(b byte) string {
	switch k.esc {
	case 1:
		if b == '[' || b == 'O' {
			k.esc = 2
		} else {
			k.esc = 0
		}
		return ""
	case 2:
		if b >= 0x40 && b <= 0x7e { // the final byte of the sequence
			k.esc = 0
			switch b {
			case 'A':
				return keyFaster
			case 'B':
				return keySlower
			}
		}
		return ""
	}
	switch b {
	case 0x1b:
		k.esc = 1
	case '+', '=':
		return keyFaster
	case '-', '_':
		return keySlower
	case ' ', 'p', 'P':
		return keyPause
	case 'q', 'Q':
		return keyStop
	case '?', 'h', 'H':
		return keyHelp
	}
	return ""
}

// keyInput reads key presses from a terminal in cbreak mode.
type keyInput struct {
	actions chan string
	restore func()
	once    sync.Once
}

// close puts the terminal back as it was. Safe to call more than once and
// on a nil keyInput.
func (k *keyInput) close() {
	if k == nil {
		return
	}
	k.once.Do(func() {
		if k.restore != nil {
			k.restore()
		}
	})
}

// chan is the actions channel (nil, never ready, without keys).
func (k *keyInput) ch() <-chan string {
	if k == nil {
		return nil
	}
	return k.actions
}

// keysWanted says whether brench run should read keys: the dashboard is on
// (see liveChoice), stdin is a terminal and --no-keys is off.
func (a *App) keysWanted(opts runOptions) bool {
	if opts.noKeys || a.getenv("BRENCH_NO_KEYS") != "" {
		return false
	}
	if _, ok := a.stdin.(*os.File); !ok || !a.stdinTTY() {
		return false
	}
	toStdout := opts.jsonOut == "-" || opts.junitOut == "-" || opts.mdOut == "-"
	_, ok := a.liveChoice(opts.live, opts.noLive, opts.quiet, toStdout)
	return ok
}

// stdinTTY reports whether stdin is a terminal.
func (a *App) stdinTTY() bool {
	f, ok := a.stdin.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// startKeys switches stdin to cbreak mode and starts reading it. It
// returns nil when the terminal cannot do that (the run goes on without keys).
func (a *App) startKeys() *keyInput {
	f, ok := a.stdin.(*os.File)
	if !ok {
		return nil
	}
	restore, err := tui.RawKeys(f)
	if err != nil {
		return nil
	}
	k := &keyInput{actions: make(chan string, 8), restore: restore}
	go readKeys(f, k.actions)
	return k
}

// readKeys parses r into actions until it fails. A full channel drops the
// key rather than block: nobody can press keys faster than 8 a tick.
func readKeys(r io.Reader, out chan<- string) {
	var p keyParser
	buf := make([]byte, 16)
	for {
		n, err := r.Read(buf)
		for _, b := range buf[:n] {
			if act := p.feed(b); act != "" {
				select {
				case out <- act:
				default:
				}
			}
		}
		if err != nil {
			return
		}
	}
}

// controllable is the part of loadtest.Engine the keys use.
type controllable interface {
	Control(action string, value int, source string) (loadtest.ControlState, error)
	ControlState() (loadtest.ControlState, error)
}

// applyKey carries out one key action (not stop or help) and returns the
// line the dashboard shows for it.
func applyKey(e controllable, action string) string {
	st, err := e.ControlState()
	if err != nil {
		return keyError(err)
	}
	var next loadtest.ControlState
	switch action {
	case keyPause:
		if st.State == loadtest.ControlPaused {
			next, err = e.Control(loadtest.ControlResume, 0, "keys")
		} else {
			next, err = e.Control(loadtest.ControlPause, 0, "keys")
		}
	case keyFaster, keySlower:
		up := action == keyFaster
		if st.OpenModel {
			n := stepLoad(st.Rate, up, 1, 0)
			if n == st.Rate {
				return "the rate is at its minimum of 1/s: space pauses"
			}
			next, err = e.Control(loadtest.ControlRate, n, "keys")
		} else {
			n := stepLoad(st.Workers, up, 1, st.MaxWorkers)
			if n == st.Workers {
				if up {
					return fmt.Sprintf("already at the run's %d workers (-c): restart with a higher -c for more", st.MaxWorkers)
				}
				return "already at 1 worker: space pauses"
			}
			next, err = e.Control(loadtest.ControlWorkers, n, "keys")
		}
	default:
		return ""
	}
	if err != nil {
		return keyError(err)
	}
	return controlNote(next)
}

// stepLoad moves v by 10% (at least 1) up or down, within [lo, hi] (hi 0:
// no upper bound here; the engine checks the rate limit).
func stepLoad(v int, up bool, lo, hi int) int {
	var n int
	if up {
		n = max(v+1, int(math.Round(float64(v)*1.1)))
	} else {
		n = min(v-1, int(math.Round(float64(v)*0.9)))
	}
	n = max(n, lo)
	if hi > 0 {
		n = min(n, hi)
	}
	return n
}

// controlNote describes the load after a change.
func controlNote(st loadtest.ControlState) string {
	load := fmt.Sprintf("rate %d/s", st.Rate)
	if !st.OpenModel {
		load = fmt.Sprintf("workers %d of %d", st.Workers, st.MaxWorkers)
	}
	switch st.State {
	case loadtest.ControlPaused:
		return "paused: space resumes at " + load + "; the report shows each load on its own"
	case loadtest.ControlStopping:
		return "stopping"
	}
	return load + " from now on; the report shows each load on its own"
}

// keysLine is the dashboard's controls line for the current state.
func keysLine(st loadtest.ControlState) string {
	load := fmt.Sprintf("+/- rate %d/s", st.Rate)
	if !st.OpenModel {
		load = fmt.Sprintf("+/- workers %d of %d", st.Workers, st.MaxWorkers)
	}
	pause := "space pause"
	if st.State == loadtest.ControlPaused {
		pause = "space resume"
	}
	return "keys  " + load + " · " + pause + " · q stop · ? help"
}

func keyError(err error) string {
	switch {
	case errors.Is(err, loadtest.ErrControlWarmup):
		return "still warming up: keys change the load once the measured window starts"
	case errors.Is(err, loadtest.ErrControlFinished):
		return "the run has finished"
	}
	return err.Error()
}

// keyNoteFor is how long a key's outcome stays on the controls line.
const keyNoteFor = 4 * time.Second
