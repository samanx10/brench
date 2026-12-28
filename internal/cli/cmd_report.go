package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/metrics"
	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
	"github.com/samanx10/brench/internal/server"
	"github.com/samanx10/brench/internal/trend"
)

const reportHelp = `Usage:
  brench report <result.json> [flags]

Turns a saved result into shareable files. The input can be a run
(brench run --json), a comparison (brench vs --json) or an LLM run
(brench llm --json); the type is detected. Use - to read stdin.
With no output flags the summary is printed to the terminal.

Outputs (use - as PATH for stdout, at most one):
      --html PATH        self-contained HTML report (no external requests)
      --svg PATH         tall poster, 1080x1350 SVG
      --og PATH          Open Graph card, 1200x630 SVG (link previews)
      --png PATH         tall poster as a 1080x1350 PNG
      --og-png PATH      Open Graph card as a 1200x630 PNG (what X, LinkedIn
                         and Slack accept for link previews)
      --badge PATH       shields-style badge SVG for a README
      --badge-png PATH   the badge as a PNG (2x, 40 px tall) for places
                         that do not show SVG
      --md PATH          Markdown summary for a PR comment or job summary
      --share-dir DIR    all of the above plus result.json into DIR
      --site DIR         a static site to deploy anywhere (GitHub Pages, S3,
                         Netlify): index.html with link-preview tags, og.png,
                         poster.png/.svg, badge.svg, result.json
      --base-url URL     where --site will be served, e.g.
                         https://you.github.io/bench; makes og:image absolute,
                         which link previews need
      --prometheus-textfile PATH
                         the run's final numbers in the Prometheus text format
                         for the node_exporter textfile collector (written
                         atomically; - for stdout). Runs only
      --metrics-label K=V  extra label on every series, repeatable
      --history FILE     a run history (brench run --history, brench serve): the
                         terminal summary, --html and --md of a run include its
                         trend finding when the run continues a worsening streak
      --open             open the HTML report in the browser (the --html or
                         --share-dir file, else one written next to the run
                         history)
      --theme T          poster theme: dark (default) or light
      --no-color         no ANSI colours in the terminal summary

Posters show the verdict, the raw numbers next to every ratio, how the load was
generated and the environment. Targets are shown without credentials or query
strings. PNGs are drawn in pure Go with the embedded Go fonts, so no browser or
rsvg-convert is needed.

Examples:
  brench run https://api.example.com --rate 200 -d 30s --json run.json
  brench report run.json --og og.svg --badge badge.svg
  brench report vs.json --share-dir share/
  brench report run.json --og-png og.png --png poster.png
  brench report run.json --site public --base-url https://you.github.io/bench
  brench report run.json --md - >> "$GITHUB_STEP_SUMMARY"
  brench report run.json --html report.html --history bench-history.json
  brench report run.json --open
`

type reportOptions struct {
	input                               string
	html, svg, og, badge, md, shareDir  string
	png, ogPNG, badgePNG, site, baseURL string
	theme                               string
	noColor                             bool
	open                                bool
	promTextfile                        string
	history                             string
	metricsLabels                       stringList
}

func parseReportArgs(args []string) (reportOptions, error) {
	var o reportOptions
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.StringVar(&o.html, "html", "", "")
	fs.StringVar(&o.svg, "svg", "", "")
	fs.StringVar(&o.svg, "poster", "", "")
	fs.StringVar(&o.og, "og", "", "")
	fs.StringVar(&o.badge, "badge", "", "")
	fs.StringVar(&o.badgePNG, "badge-png", "", "")
	fs.StringVar(&o.md, "md", "", "")
	fs.StringVar(&o.md, "markdown", "", "")
	fs.StringVar(&o.shareDir, "share-dir", "", "")
	fs.StringVar(&o.png, "png", "", "")
	fs.StringVar(&o.ogPNG, "og-png", "", "")
	fs.StringVar(&o.site, "site", "", "")
	fs.StringVar(&o.baseURL, "base-url", "", "")
	fs.StringVar(&o.theme, "theme", "", "")
	fs.StringVar(&o.history, "history", "", "")
	fs.BoolVar(&o.noColor, "no-color", false, "")
	fs.BoolVar(&o.open, "open", false, "")
	fs.StringVar(&o.promTextfile, "prometheus-textfile", "", "")
	fs.Var(&o.metricsLabels, "metrics-label", "")

	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return o, errHelp
			}
			return o, usageError{flagx.Explain(err, fs)}
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	switch len(positional) {
	case 0:
		return o, usagef("missing input file: brench report result.json (write one with brench run URL --json result.json, or - to read stdin)")
	case 1:
		o.input = positional[0]
	default:
		return o, usagef("expected one input file, got %d: %s", len(positional), strings.Join(positional, " "))
	}
	if !share.ValidTheme(o.theme) {
		return o, usagef("--theme must be dark or light, got %q", o.theme)
	}
	n := 0
	if len(o.metricsLabels) > 0 && o.promTextfile == "" {
		return o, usagef("--metrics-label applies to --prometheus-textfile")
	}
	if _, err := metrics.ParseLabels(o.metricsLabels); err != nil {
		return o, usageError{err}
	}
	for _, p := range []string{o.html, o.svg, o.og, o.badge, o.md, o.png, o.ogPNG, o.badgePNG, o.promTextfile} {
		if p == "-" {
			n++
		}
	}
	if n > 1 {
		return o, usagef("only one output can be - (stdout)")
	}
	if o.shareDir == "-" {
		return o, usagef("--share-dir needs a directory")
	}
	if o.site == "-" {
		return o, usagef("--site needs a directory")
	}
	if o.baseURL != "" {
		if o.site == "" {
			return o, usagef("--base-url only applies to --site DIR")
		}
		u, err := checkBaseURL("--base-url", o.baseURL)
		if err != nil {
			return o, err
		}
		o.baseURL = u
	}
	return o, nil
}

func (a *App) report(args []string) int {
	o, err := parseReportArgs(args)
	if errors.Is(err, errHelp) {
		a.showHelp(reportHelp)
		return ExitOK
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help report' for usage.\n", err)
		return ExitUsage
	}

	var data []byte
	if o.input == "-" {
		data, err = io.ReadAll(io.LimitReader(os.Stdin, 256<<20))
	} else {
		data, err = os.ReadFile(o.input)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", readErr(o.input, "input", err))
		return ExitUsage
	}
	doc, err := share.Decode(data)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %s: %v\nbrench report reads what 'brench run --json', 'brench vs --json' or 'brench llm --json' wrote.\n", o.input, err)
		return ExitUsage
	}
	doc = redactDoc(doc)
	ropts := share.Options{Theme: o.theme}
	var hist []models.FinalResult
	if o.history != "" {
		if doc.Kind != share.KindRun {
			fmt.Fprintln(a.stderr, "brench: --history works with a run result (brench run --json), not a comparison or an LLM run")
			return ExitUsage
		}
		if hist, err = loadHistory(o.history); err != nil {
			fmt.Fprintf(a.stderr, "brench: --history: %v\n", err)
			return ExitUsage
		}
	}
	htmlOut := func(w io.Writer) error {
		if doc.Kind == share.KindRun {
			return server.RenderReportWith(w, *doc.Run, hist)
		}
		return writeHTML(w, doc)
	}
	mdOut := func(w io.Writer) error {
		if doc.Kind == share.KindRun {
			return writeMarkdown(w, *doc.Run, hist)
		}
		return writeMarkdownDoc(w, doc)
	}

	outs := []struct {
		flag, path string
		render     func(io.Writer) error
	}{
		{"--html", o.html, htmlOut},
		{"--svg", o.svg, func(w io.Writer) error { return writeString(w, poster(doc, ropts)) }},
		{"--og", o.og, func(w io.Writer) error { return writeString(w, ogCard(doc, ropts)) }},
		{"--badge", o.badge, func(w io.Writer) error { return writeString(w, badge(doc)) }},
		{"--md", o.md, mdOut},
		{"--png", o.png, func(w io.Writer) error { return share.PNG(w, poster(doc, ropts)) }},
		{"--og-png", o.ogPNG, func(w io.Writer) error { return share.PNG(w, ogCard(doc, ropts)) }},
		{"--badge-png", o.badgePNG, func(w io.Writer) error { return writeBadgePNG(w, doc) }},
	}
	code := ExitOK
	wrote := false
	var files []string // written, for one "wrote ..." line as brench run prints
	for _, out := range outs {
		if out.path == "" {
			continue
		}
		wrote = true
		if err := a.writeOutput(out.path, out.render); err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", writeErr(out.flag, out.path, err))
			code = ExitRunFailed
		} else if out.path != "-" {
			files = append(files, out.path)
		}
	}
	if o.shareDir != "" {
		wrote = true
		files, err := writeShareDir(o.shareDir, doc, ropts)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench: --share-dir %s: %v\n", o.shareDir, err)
			code = ExitRunFailed
		} else {
			fmt.Fprintf(a.stderr, "wrote %s\n", strings.Join(files, ", "))
		}
	}
	if o.promTextfile != "" {
		wrote = true
		if err := a.writePromTextfile(o, doc); err != nil {
			fmt.Fprintf(a.stderr, "brench: --prometheus-textfile %s: %v\n", o.promTextfile, err)
			code = ExitRunFailed
		} else if o.promTextfile != "-" {
			files = append(files, o.promTextfile)
		}
	}
	if len(files) > 0 {
		fmt.Fprintf(a.stderr, "wrote %s\n", strings.Join(files, ", "))
	}
	if o.site != "" {
		wrote = true
		files, err := writeSite(o.site, o.baseURL, doc, ropts)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench: --site %s: %v\n", o.site, err)
			code = ExitRunFailed
		} else {
			fmt.Fprintf(a.stderr, "wrote %d files to %s\n", len(files), o.site)
			if o.baseURL == "" {
				fmt.Fprintln(a.stderr, "note: without --base-url the og:image URL is relative; most link previews need an absolute one")
			}
		}
	}
	if o.open {
		if c := a.openReport(o, doc, htmlOut); c != ExitOK {
			code = c
		}
		wrote = true
	}
	if !wrote {
		switch doc.Kind {
		case share.KindRun:
			RenderReport(a.stdout, *doc.Run, ReportOptions{Color: a.colorFor(a.stdout, o.noColor), Width: a.lineWidth(a.stdout), History: hist})
		default:
			if err := writeMarkdownDoc(a.stdout, doc); err != nil {
				code = ExitRunFailed
			}
		}
	}
	return code
}

// writePromTextfile writes a saved run's final numbers for the
// node_exporter textfile collector.
func (a *App) writePromTextfile(o reportOptions, doc share.Doc) error {
	if doc.Kind != share.KindRun || doc.Run == nil {
		return errors.New("only a run result (brench run --json) can be exported as metrics")
	}
	fr := *doc.Run
	labels, _ := metrics.ParseLabels(o.metricsLabels)
	proto := fr.Test.Config.Protocol
	if proto == "" {
		proto = models.ProtocolHTTP
	}
	snap := metrics.FromResult(fr)
	version := ""
	if fr.Environment != nil {
		version = fr.Environment.BrenchVersion
	}
	c := metrics.NewCollector(func() metrics.Snapshot { return snap }, metrics.Options{Run: fr.Test.Config.Name, Protocol: proto, Labels: labels, Version: version})
	fams, _ := c.Collect()
	if o.promTextfile == "-" {
		return metrics.WriteProm(a.stdout, fams)
	}
	return metrics.WriteTextfile(o.promTextfile, fams)
}

func writeString(w io.Writer, s string) error {
	_, err := io.WriteString(w, s)
	return err
}

func poster(d share.Doc, o share.Options) string {
	switch d.Kind {
	case share.KindComparison:
		return share.VsPoster(*d.Comparison, o)
	case share.KindLLM:
		return share.LLMPoster(*d.LLM, o)
	}
	return share.RunPoster(*d.Run, o)
}

func ogCard(d share.Doc, o share.Options) string {
	switch d.Kind {
	case share.KindComparison:
		return share.VsOG(*d.Comparison, o)
	case share.KindLLM:
		return share.LLMOG(*d.LLM, o)
	}
	return share.RunOG(*d.Run, o)
}

func badge(d share.Doc) string {
	switch d.Kind {
	case share.KindComparison:
		return share.VsBadge(*d.Comparison)
	case share.KindLLM:
		return share.LLMBadge(*d.LLM)
	}
	return share.RunBadge(*d.Run)
}

func badgeText(d share.Doc) (label, msg, color string) {
	switch d.Kind {
	case share.KindComparison:
		return share.VsBadgeText(*d.Comparison)
	case share.KindLLM:
		return share.LLMBadgeText(*d.LLM)
	}
	return share.RunBadgeText(*d.Run)
}

func badgePNG(d share.Doc) ([]byte, error) {
	return share.BadgePNG(badgeText(d))
}

func writeBadgePNG(w io.Writer, d share.Doc) error {
	b, err := badgePNG(d)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func writeHTML(w io.Writer, d share.Doc) error {
	switch d.Kind {
	case share.KindComparison:
		return server.RenderCompareReport(w, *d.Comparison)
	case share.KindLLM:
		return server.RenderLLMReport(w, *d.LLM)
	}
	return server.RenderReport(w, *d.Run)
}

func writeMarkdownDoc(w io.Writer, d share.Doc) error {
	switch d.Kind {
	case share.KindComparison:
		return share.VsMarkdown(w, *d.Comparison)
	case share.KindLLM:
		return share.LLMMarkdown(w, *d.LLM)
	}
	return WriteMarkdown(w, *d.Run)
}

func writeJSONDoc(w io.Writer, d share.Doc) error {
	switch d.Kind {
	case share.KindComparison:
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(d.Comparison)
	case share.KindLLM:
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(d.LLM)
	}
	return WriteJSON(w, *d.Run)
}

// redactDoc strips sensitive headers from every config inside the document,
// the same way run --json does, so shared files never carry credentials.
func redactDoc(d share.Doc) share.Doc {
	switch d.Kind {
	case share.KindRun:
		r := redactResult(*d.Run)
		d.Run = &r
	case share.KindComparison:
		c := *d.Comparison
		c.Config.Base.Headers = redactHeaders(c.Config.Base.Headers)
		c.Config.Base = redactProtocol(c.Config.Base)
		c.A.Result = redactResult(c.A.Result)
		c.B.Result = redactResult(c.B.Result)
		d.Comparison = &c
	}
	return d
}

// shareFiles are the files --share-dir writes, in order.
var shareFiles = []string{"report.html", "poster.svg", "og.svg", "poster.png", "og.png", "badge.svg", "badge.png", "summary.md", "result.json"}

// writeShareDir writes every shareable artifact of d into dir (created if
// needed) and returns the paths written.
func writeShareDir(dir string, d share.Doc, o share.Options) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	d = redactDoc(d)
	renderers := map[string]func(io.Writer) error{
		"report.html": func(w io.Writer) error { return writeHTML(w, d) },
		"poster.svg":  func(w io.Writer) error { return writeString(w, poster(d, o)) },
		"og.svg":      func(w io.Writer) error { return writeString(w, ogCard(d, o)) },
		"poster.png":  func(w io.Writer) error { return share.PNG(w, poster(d, o)) },
		"og.png":      func(w io.Writer) error { return share.PNG(w, ogCard(d, o)) },
		"badge.svg":   func(w io.Writer) error { return writeString(w, badge(d)) },
		"badge.png":   func(w io.Writer) error { return writeBadgePNG(w, d) },
		"summary.md":  func(w io.Writer) error { return writeMarkdownDoc(w, d) },
		"result.json": func(w io.Writer) error { return writeJSONDoc(w, d) },
	}
	return writeFiles(dir, shareFiles, renderers)
}

// WriteShareDirRun writes the share files for a finished run. `brench run
// --share-dir` calls it; other commands (vs, llm) can call WriteShareDir.
func WriteShareDirRun(dir string, r models.FinalResult) ([]string, error) {
	return writeShareDir(dir, share.Doc{Kind: share.KindRun, Run: &r}, share.Options{})
}

// WriteShareDir writes the share files for any decoded brench document.
func WriteShareDir(dir string, d share.Doc) ([]string, error) {
	return writeShareDir(dir, d, share.Options{})
}

// openReport opens the HTML report of a report command: the --html file,
// the --share-dir report, or a new file next to the run history.
func (a *App) openReport(o reportOptions, doc share.Doc, html func(io.Writer) error) int {
	switch {
	case o.html != "" && o.html != "-":
		a.open(o.html)
	case o.shareDir != "":
		a.open(filepath.Join(o.shareDir, "report.html"))
	default:
		name := "report"
		if doc.Kind == share.KindRun && doc.Run != nil {
			name = trend.ShortID(doc.Run.Test.ID)
		}
		file := a.reportFile(name)
		if err := a.writeOutput(file, html); err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", writeErr("--open", file, err))
			return ExitRunFailed
		}
		a.open(file)
	}
	return ExitOK
}
