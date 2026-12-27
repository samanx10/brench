package cli

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
	"github.com/samanx10/brench/internal/server"
)

// outputTarget is one machine-readable output of a run: a format and a path
// ("-" is stdout).
type outputTarget struct {
	flag   string // the flag that asked for it, for error messages
	format string // json, junit, md, html, csv (windows) or csv:steps
	path   string
}

// outputFormats are the formats -o/--output takes, with their aliases.
var outputFormats = map[string]string{
	"json": "json", "junit": "junit", "xml": "junit", "md": "md", "markdown": "md",
	"html": "html", "csv": "csv", "csv:windows": "csv", "csv:steps": "csv:steps", "text": "text", "quiet": "quiet",
}

// extFormats maps a file extension to its format for -o PATH.
var extFormats = map[string]string{".json": "json", ".xml": "junit", ".md": "md", ".markdown": "md", ".html": "html", ".htm": "html", ".csv": "csv"}

// formatFor is the format of -o PATH: by extension, and FILE.steps.csv
// writes the per-step table instead of the per-second windows.
func formatFor(path string) (string, bool) {
	l := strings.ToLower(path)
	if strings.HasSuffix(l, ".steps.csv") {
		return "csv:steps", true
	}
	f, ok := extFormats[filepath.Ext(l)]
	return f, ok
}

// outputTargets lists every output the flags ask for. -o FORMAT writes that
// format to stdout; -o PATH writes the format its extension names.
func (o *runOptions) outputTargets() ([]outputTarget, error) {
	var out []outputTarget
	for _, t := range []outputTarget{
		{"--json", "json", o.jsonOut}, {"--junit", "junit", o.junitOut}, {"--md", "md", o.mdOut},
		{"--html", "html", o.htmlOut}, {"--csv", "csv", o.csvOut},
	} {
		if t.path != "" {
			out = append(out, t)
		}
	}
	if o.set["output"] {
		v := strings.TrimSpace(o.output)
		if f, ok := outputFormats[strings.ToLower(v)]; ok {
			switch f {
			case "text":
			case "quiet":
				o.quiet = true
			default:
				out = append(out, outputTarget{"-o", f, "-"})
			}
		} else if f, ok := formatFor(v); ok {
			out = append(out, outputTarget{"-o", f, v})
		} else {
			return nil, usagef("-o %q: give a format (json, md, junit, html, csv, csv:steps, text, quiet) to print it, or a file ending in .json, .md, .xml, .html, .csv or .steps.csv", o.output)
		}
	}
	stdout := 0
	for _, t := range out {
		if t.path == "-" {
			stdout++
		}
	}
	if stdout > 1 {
		return nil, usagef("only one output can go to stdout (-o FORMAT or a flag with -): send the others to files")
	}
	for _, t := range out {
		if t.path != "-" && o.configPath != "" && o.configPath != "-" && samePath(t.path, o.configPath) {
			return nil, usagef("%s %s would overwrite the config file the run reads (-f %s): write the result to another file", t.flag, t.path, o.configPath)
		}
	}
	return out, nil
}

// samePath reports whether a and b are the same existing file.
func samePath(a, b string) bool {
	ia, err := os.Stat(a)
	if err != nil {
		return false
	}
	ib, err := os.Stat(b)
	return err == nil && os.SameFile(ia, ib)
}

// mdPaths are the paths of the Markdown targets ("-" is stdout).
func mdPaths(targets []outputTarget) []string {
	var out []string
	for _, t := range targets {
		if t.format == "md" {
			out = append(out, t.path)
		}
	}
	return out
}

// toStdout reports whether one of targets writes to stdout (the human report
// then moves to stderr so the two never mix).
func toStdout(targets []outputTarget) bool {
	for _, t := range targets {
		if t.path == "-" {
			return true
		}
	}
	return false
}

// writeRunOutputs writes every target for a finished run; it returns
// ExitRunFailed when one could not be written.
func (a *App) writeRunOutputs(targets []outputTarget, safe models.FinalResult) int {
	code, _ := a.writeRunOutputFiles(targets, safe)
	return code
}

// writeRunOutputFiles is writeRunOutputs that also returns the files it
// wrote (not stdout), for the "wrote r.json, r.html" line.
func (a *App) writeRunOutputFiles(targets []outputTarget, safe models.FinalResult) (int, []string) {
	code := ExitOK
	var wrote []string
	for _, t := range targets {
		render := func(w io.Writer) error {
			switch t.format {
			case "json":
				return WriteJSON(w, safe)
			case "junit":
				return WriteJUnit(w, safe)
			case "md":
				return writeMarkdown(w, safe, a.runHist)
			case "html":
				return server.RenderReportWith(w, safe, a.runHist)
			case "csv":
				return WriteCSV(w, safe)
			case "csv:steps":
				if err := share.StepsCSV(w, safe); errors.Is(err, share.ErrNoCSVData) {
					return errors.New("no steps to write: csv:steps is for scenario runs (steps in a config, or brench import har)")
				} else if err != nil {
					return err
				}
				return nil
			}
			return fmt.Errorf("unknown format %q", t.format)
		}
		if err := a.writeOutput(t.path, render); err != nil {
			fmt.Fprintf(a.stderr, "brench: write %s %s: %v\n", t.flag, t.path, err)
			code = ExitRunFailed
		} else if t.path != "-" {
			wrote = append(wrote, t.path)
		}
	}
	return code, wrote
}

// WriteCSV writes the per-second windows of a run (render.WindowsCSV, the
// one CSV writer every brench output uses). A run with no windows (it failed
// before measuring) gets the header row only, so scripts still parse it.
func WriteCSV(w io.Writer, r models.FinalResult) error {
	err := share.WindowsCSV(w, r)
	if errors.Is(err, share.ErrNoCSVData) {
		cw := csv.NewWriter(w)
		_ = cw.Write(share.WindowsCSVHeader)
		cw.Flush()
		return cw.Error()
	}
	return err
}

// exitFor is the exit code of a finished run (see the Exit constants).
func exitFor(res models.FinalResult, outputs int, interrupted bool) int {
	switch {
	case res.Test.Status == models.StatusFailed:
		return ExitRunFailed
	case outputs != ExitOK:
		return outputs
	case res.Aborted != nil: // --abort-on-fail: an SLO check failed
		return ExitAssertions
	case interrupted:
		return ExitInterrupted
	case res.Assertions != nil && !res.Assertions.Passed:
		return ExitAssertions
	case res.SLO != nil && !res.SLO.Pass:
		return ExitAssertions
	case res.Baseline != nil && res.Baseline.Regressed:
		return ExitAssertions
	case resultFailed(res):
		// every request failed, or a check failed on every response
		return ExitAssertions
	}
	return ExitOK
}
