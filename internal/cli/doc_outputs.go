package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/llm"
	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
	"github.com/samanx10/brench/internal/server"
)

// Outputs of brench vs and brench llm, with the same flags as run: -o FORMAT
// prints one format to stdout, -o FILE writes the format its extension
// names, and --json/--md/--html/--csv PATH write one each ("-" is stdout).

// vsOutputFormats are the formats vs -o takes. csv is the metrics table,
// csv:rounds one row per round of each side.
var vsOutputFormats = map[string]string{
	"json": "json", "md": "md", "markdown": "md", "html": "html",
	"csv": "csv", "csv:metrics": "csv", "csv:rounds": "csv:rounds", "text": "text", "quiet": "quiet",
}

// llmOutputFormats are the formats llm -o takes (csv: one row per level).
var llmOutputFormats = map[string]string{
	"json": "json", "md": "md", "markdown": "md", "html": "html", "csv": "csv", "text": "text",
}

// docFormatFor is the format of -o FILE by its extension; for vs,
// FILE.rounds.csv writes the rounds table.
func docFormatFor(path string, rounds bool) (string, bool) {
	l := strings.ToLower(path)
	if rounds && strings.HasSuffix(l, ".rounds.csv") {
		return "csv:rounds", true
	}
	switch filepath.Ext(l) {
	case ".json":
		return "json", true
	case ".md", ".markdown":
		return "md", true
	case ".html", ".htm":
		return "html", true
	case ".csv":
		return "csv", true
	}
	return "", false
}

// docTargets lists every output asked for: the fixed flags, then -o (when
// set). quiet reports -o quiet (vs only).
func docTargets(fixed []outputTarget, output string, outputSet bool, formats map[string]string, rounds bool, usage string) (targets []outputTarget, quiet bool, err error) {
	var outputs []string
	if outputSet {
		outputs = []string{output}
	}
	return docTargetsAll(fixed, outputs, formats, rounds, usage)
}

// docTargetsAll is docTargets for every -o given (-o r.json -o r.html).
func docTargetsAll(fixed []outputTarget, outputs []string, formats map[string]string, rounds bool, usage string) (targets []outputTarget, quiet bool, err error) {
	for _, t := range fixed {
		if t.path != "" {
			targets = append(targets, t)
		}
	}
	for _, output := range outputs {
		v := strings.TrimSpace(output)
		if f, ok := formats[strings.ToLower(v)]; ok {
			switch f {
			case "text":
			case "quiet":
				quiet = true
			default:
				targets = append(targets, outputTarget{"-o", f, "-"})
			}
		} else if f, ok := docFormatFor(v, rounds); ok {
			targets = append(targets, outputTarget{"-o", f, v})
		} else {
			return nil, false, usagef("-o %q: %s", output, usage)
		}
	}
	n := 0
	for _, t := range targets {
		if t.path == "-" {
			n++
		}
	}
	if n > 1 {
		return nil, false, usagef("only one output can go to stdout (-o FORMAT or a flag with -): send the others to files")
	}
	return targets, quiet, nil
}

const vsOutputUsage = "give a format (json, md, html, csv, csv:rounds, text, quiet) to print it, or a file ending in .json, .md, .html, .csv or .rounds.csv"
const llmOutputUsage = "give a format (json, md, html, csv, text) to print it, or a file ending in .json, .md, .html or .csv"

// writeComparisonOutput renders one output of a comparison.
func writeComparisonOutput(w io.Writer, format string, c models.Comparison) error {
	switch format {
	case "json":
		return writeComparisonJSON(w, c)
	case "md":
		return compare.WriteMarkdown(w, c)
	case "html":
		return server.RenderCompareReport(w, c)
	case "csv", "csv:rounds":
		table := share.CSVMetrics
		if format == "csv:rounds" {
			table = share.CSVRounds
		}
		err := share.VsCSV(w, c, table)
		if errors.Is(err, share.ErrNoCSVData) {
			return fmt.Errorf("no rows to write: the comparison has no %s (no round finished)", table)
		}
		return err
	}
	return fmt.Errorf("unknown format %q", format)
}

// writeLLMOutput renders one output of an LLM run.
func writeLLMOutput(w io.Writer, format string, run models.LLMRun) error {
	switch format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(run)
	case "md":
		llm.WriteMarkdown(w, run)
		return nil
	case "html":
		return server.RenderLLMReport(w, run)
	case "csv":
		err := share.LLMLevelsCSV(w, run)
		if errors.Is(err, share.ErrNoCSVData) {
			return errors.New("no rows to write: no concurrency level finished")
		}
		return err
	}
	return fmt.Errorf("unknown format %q", format)
}
