// Command ttycheck checks brench's live dashboard in a real terminal.
//
// On Windows it runs a command inside a ConPTY pseudo-console (the same
// machinery Windows Terminal uses), captures the VT stream conhost renders,
// sends Ctrl-C after a while and checks the result. Anywhere it can replay a
// captured stream (for example a typescript from util-linux `script`).
//
//	go run . run -cols 80,120 -stop-after 4s -out ../../docs/samples -name win -- \
//	    ..\..\brench.exe run http://127.0.0.1:18350/ --allow-private --rate 500 -d 30s --live
//	go run . analyze -cols 80 -name linux-80 -out ../../docs/samples capture.typescript
//
// The checks, on an emulated screen of the given size:
//
//   - in place: the live phase scrolls fewer lines than the screen is tall,
//     so frames overwrite each other instead of piling up in scrollback. The
//     redraw mode is reported: a dashboard (CSI A or CSI H), a progress line
//     redrawn with "\r" (what brench uses when the terminal is too narrow for
//     the dashboard), or a log of finished lines (vs rounds at narrow widths);
//   - width: no live cell lands in the last column and nothing wraps;
//   - report: the command's final report is in the transcript after Ctrl-C
//     (run: "Verdict" and "Responses"; vs: "Verdict" and "Side by side"; llm:
//     the "At concurrency" summary and the "ITL:" legend; ws and grpc:
//     "Verdict" and "What this means"; -kind picks the set,
//     auto reads it from the command), and the exit code is 130 when known.
//
// It writes <name>.ansi (the raw stream), <name>-live.txt (the screen at
// the moment Ctrl-C was sent) and <name>-final.txt (the whole transcript).
//
// ttycheck script drives an interactive command (brench init) with a steps
// file of expect/send lines; see script.go.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(os.Args[2:])
	case "analyze":
		err = cmdAnalyze(os.Args[2:])
	case "script":
		err = cmdScript(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ttycheck:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: ttycheck run [flags] -- command args...\n       ttycheck script -steps FILE [flags] -- command args...\n       ttycheck analyze [flags] capture-file")
	os.Exit(2)
}

type common struct {
	cols string
	rows int
	out  string
	name string
	kind string
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.cols, "cols", "80,120", "comma-separated terminal widths to check")
	fs.IntVar(&c.rows, "rows", 32, "terminal height")
	fs.StringVar(&c.out, "out", "", "directory for captured frames (none when empty)")
	fs.StringVar(&c.name, "name", "ttycheck", "file name prefix; the width is appended")
	fs.StringVar(&c.kind, "kind", "auto", "which final report to look for: run, vs, llm, ws, grpc, or auto (from the command)")
}

// reportMarkers are the lines each command's final report always prints.
var reportMarkers = map[string][]string{
	"run": {"Verdict", "Responses"},
	"vs":  {"Verdict", "Side by side"},
	"llm": {"At concurrency", "ITL: gap"},
	// WebSocket and gRPC reports name messages and calls, not responses
	"ws":   {"Verdict", "What this means"},
	"grpc": {"Verdict", "What this means"},
}

// kindOf picks the report kind for a command line: the first argument that
// is a brench subcommand with its own report.
func kindOf(kind string, cmd []string) (string, error) {
	if kind != "auto" {
		if _, ok := reportMarkers[kind]; !ok {
			return "", fmt.Errorf("bad -kind %q: want run, vs, llm, ws, grpc or auto", kind)
		}
		return kind, nil
	}
	for _, a := range cmd[min(1, len(cmd)):] {
		switch a {
		case "vs", "llm", "ws", "grpc":
			return a, nil
		}
		if !strings.HasPrefix(a, "-") {
			break
		}
	}
	return "run", nil
}

func (c *common) widths() ([]int, error) {
	var ws []int
	for _, s := range strings.Split(c.cols, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 20 {
			return nil, fmt.Errorf("bad width %q", s)
		}
		ws = append(ws, n)
	}
	return ws, nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	var c common
	c.register(fs)
	stopAfter := fs.Duration("stop-after", 4*time.Second, "send Ctrl-C this long after start")
	timeout := fs.Duration("timeout", 60*time.Second, "kill the command if it has not exited by then")
	fs.Parse(args)
	cmd := fs.Args()
	if len(cmd) == 0 {
		return fmt.Errorf("no command; put it after --")
	}
	ws, err := c.widths()
	if err != nil {
		return err
	}
	kind, err := kindOf(c.kind, cmd)
	if err != nil {
		return err
	}
	failed := 0
	for _, w := range ws {
		capt, err := runPTY(cmd, w, c.rows, *stopAfter, *timeout)
		if err != nil {
			return fmt.Errorf("%d cols: %w", w, err)
		}
		res := analyze(capt.out, w, c.rows, capt.ctrlAt, capt.exitCode, kind)
		if !report(res, &c, w) {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d widths failed", failed, len(ws))
	}
	return nil
}

func cmdAnalyze(args []string) error {
	fs := flag.NewFlagSet("analyze", flag.ExitOnError)
	var c common
	c.register(fs)
	exit := fs.Int("exit", -1, "exit code of the captured command (-1: unknown)")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("analyze takes one capture file")
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	data = stripScriptHeader(data)
	ws, err := c.widths()
	if err != nil {
		return err
	}
	if len(ws) != 1 {
		return fmt.Errorf("analyze needs exactly one width (the one the capture ran at)")
	}
	// A raw unix stream has no Ctrl-C marker: the live phase ends with the
	// last complete frame (Screen.Draw ends each one with CSI K CSI J) before
	// the dashboard shows the cursor again (Screen.Clear).
	end := bytes.LastIndex(data, []byte("\x1b[?25h"))
	if end > 0 {
		if i := bytes.LastIndex(data[:end], []byte("\x1b[K\x1b[J")); i >= 0 {
			end = i + len("\x1b[K\x1b[J")
		}
	}
	kind := c.kind
	if kind == "auto" {
		kind = "run"
	}
	if _, ok := reportMarkers[kind]; !ok {
		return fmt.Errorf("bad -kind %q: want run, vs or llm", c.kind)
	}
	if !report(analyze(data, ws[0], c.rows, end, *exit, kind), &c, ws[0]) {
		return fmt.Errorf("checks failed")
	}
	return nil
}

// stripScriptHeader drops util-linux script's "Script started" and "Script
// done" lines, which are not terminal output.
func stripScriptHeader(b []byte) []byte {
	if bytes.HasPrefix(b, []byte("Script started")) {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	if i := bytes.LastIndex(b, []byte("\nScript done")); i >= 0 {
		b = b[:i+1]
	}
	return b
}

type result struct {
	cols, rows int
	raw        []byte
	liveScreen string
	transcript string
	exitCode   int
	kind       string
	mode       string // dashboard, progress line or log

	liveBytes, cursorUps, cursorPos, erases, rewinds int
	liveScrolls, liveLastCol, liveWraps              int
	liveMaxWidth                                     int

	inPlace, widthOK, reportOK, exitOK bool
}

// analyze replays out on a cols×rows screen. liveEnd is the byte offset where
// the live phase ends (-1: the whole stream).
func analyze(out []byte, cols, rows, liveEnd, exitCode int, kind string) result {
	if liveEnd < 0 || liveEnd > len(out) {
		liveEnd = len(out)
	}
	t := newVT(cols, rows)
	t.Write(out[:liveEnd])
	r := result{cols: cols, rows: rows, raw: out, exitCode: exitCode, kind: kind, liveBytes: liveEnd,
		cursorUps: t.cursorUps, cursorPos: t.cursorPos, erases: t.eraseLines + t.eraseDisplay, rewinds: t.lineRewinds,
		liveScrolls: t.scrolls, liveLastCol: t.lastColHits, liveWraps: t.wraps,
		liveScreen: t.Text(), liveMaxWidth: t.widest}
	t.Write(out[liveEnd:])
	r.transcript = strings.Join(t.back, "\n") + "\n" + t.Text()

	// What matters is that frames do not pile up in scrollback. How the
	// command redraws depends on the width: below about 60 columns brench
	// has no dashboard and redraws one progress line with "\r" (run, llm)
	// or prints one finished line per round (vs). Requiring cursor moves
	// there flagged those correct outputs as failures.
	switch {
	case r.cursorUps+r.cursorPos >= 3:
		r.mode = "dashboard"
	case r.rewinds >= 3:
		r.mode = "progress line"
	default:
		r.mode = "log"
	}
	r.inPlace = r.liveScrolls < rows
	r.widthOK = r.liveLastCol == 0 && r.liveWraps == 0 && r.liveMaxWidth < cols
	r.reportOK = true
	for _, m := range reportMarkers[kind] {
		r.reportOK = r.reportOK && strings.Contains(r.transcript, m)
	}
	r.exitOK = exitCode == -1 || exitCode == 130
	return r
}

func report(r result, c *common, w int) bool {
	ok := r.inPlace && r.widthOK && r.reportOK && r.exitOK
	mark := func(b bool) string {
		if b {
			return "ok  "
		}
		return "FAIL"
	}
	fmt.Printf("== %d x %d: %s\n", r.cols, r.rows, map[bool]string{true: "PASS", false: "FAIL"}[ok])
	fmt.Printf("  %s in place: %s; %d cursor-up, %d cursor-position, %d line rewinds, %d erase sequences; %d lines scrolled during the live phase (%d bytes)\n",
		mark(r.inPlace), r.mode, r.cursorUps, r.cursorPos, r.rewinds, r.erases, r.liveScrolls, r.liveBytes)
	fmt.Printf("  %s width:    widest live cell column %d of %d; %d cells in the last column; %d wraps\n",
		mark(r.widthOK), r.liveMaxWidth, r.cols, r.liveLastCol, r.liveWraps)
	fmt.Printf("  %s report:   %s final report after Ctrl-C (%s)\n", mark(r.reportOK), r.kind, strings.Join(reportMarkers[r.kind], " + "))
	fmt.Printf("  %s exit:     %d (want 130)\n", mark(r.exitOK), r.exitCode)
	if c.out != "" {
		base := filepath.Join(c.out, fmt.Sprintf("%s-%d", c.name, w))
		os.MkdirAll(c.out, 0o755)
		os.WriteFile(base+".ansi", redactTitles(r.raw), 0o644)
		os.WriteFile(base+"-live.txt", []byte(r.liveScreen), 0o644)
		os.WriteFile(base+"-final.txt", []byte(r.transcript), 0o644)
		fmt.Printf("  frames: %s.ansi, -live.txt, -final.txt\n", base)
	}
	return ok
}

// titleRE matches OSC 0/1/2 window-title sequences. ConPTY sets the title to
// the full command line, which holds local paths (and so the user name).
var titleRE = regexp.MustCompile("\x1b\\][012];[^\x07\x1b]*(\x07|\x1b\\\\)")

// redactTitles replaces window titles in a saved stream with "brench".
func redactTitles(b []byte) []byte {
	return titleRE.ReplaceAll(b, []byte("\x1b]0;brench\x07"))
}

// capture is what runPTY returns.
type capture struct {
	out      []byte
	ctrlAt   int // offset in out when Ctrl-C was sent
	exitCode int
}
