// Command mangen writes the man pages and shell completion scripts that the
// release archives and the Homebrew cask ship, from brench's own help text:
//
//	go run ./scripts/mangen          # rewrite packaging/man and packaging/completions
//	go run ./scripts/mangen -check   # fail if either is stale
//
// The pages are the `brench help <command>` text in a man page frame, so they
// cannot drift from the binary. Run it from the repository root after
// changing any help text; TestGeneratedUpToDate fails otherwise.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/cli"
)

// pages are the subcommands with their own page, and the one-line summary
// used in NAME and in brench(1)'s SEE ALSO.
var pages = []struct{ cmd, summary string }{
	{"run", "benchmark a URL or a config file"},
	{"probe", "send one request and show the request, response and timings"},
	{"curl", "benchmark the request a curl command makes"},
	{"import", "make a config from a browser HAR, an OpenAPI spec or an MCP server"},
	{"ws", "benchmark a WebSocket server"},
	{"grpc", "benchmark gRPC calls, unary or streaming"},
	{"gate", "fail CI on a significant performance regression"},
	{"find", "find the highest rate a target sustains within an SLO"},
	{"vs", "compare two targets in interleaved rounds"},
	{"serve", "start the local web UI"},
	{"mcp", "MCP server on stdio for coding agents"},
	{"agent", "load agent for distributed runs"},
	{"llm", "benchmark a streaming LLM endpoint"},
	{"report", "posters, badges, HTML and Markdown from a saved result"},
	{"history", "the run history: list, show, remove, and trends over time"},
	{"last", "show the newest run again"},
	{"again", "repeat a saved run and compare with it"},
	{"diff", "compare two saved runs"},
	{"ls", "list the named benchmarks of a project file"},
	{"share", "upload a result to a share server"},
	{"share-server", "self-hosted share links with link previews"},
	{"doctor", "check this machine and a target for a trustworthy benchmark"},
	{"init", "write a commented brench.yaml"},
	{"validate", "check config files without sending load"},
	{"schema", "print the JSON Schema of brench config files"},
	{"quickstart", "a 5-second demo on a built-in server"},
	{"completion", "shell completion scripts"},
	{"version", "print version information, optionally check for a newer release"},
}

// completions maps each shell to the file name its package managers expect.
var completions = []struct{ shell, file string }{
	{"bash", "brench.bash"},
	{"zsh", "_brench"},
	{"fish", "brench.fish"},
	{"powershell", "brench.ps1"},
}

const outDir = "packaging"

func main() {
	check := flag.Bool("check", false, "do not write: fail if packaging/man or packaging/completions is stale")
	flag.Parse()
	files, err := build()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mangen:", err)
		os.Exit(1)
	}
	if *check {
		if p := stale(files); len(p) > 0 {
			fmt.Fprintf(os.Stderr, "mangen: stale, run `go run ./scripts/mangen`:\n  %s\n", strings.Join(p, "\n  "))
			os.Exit(1)
		}
		return
	}
	if err := write(files); err != nil {
		fmt.Fprintln(os.Stderr, "mangen:", err)
		os.Exit(1)
	}
	fmt.Printf("mangen: wrote %d files under %s/\n", len(files), outDir)
}

// run calls the CLI in-process and returns what it printed to stdout.
func run(args ...string) (string, error) {
	var out, errb bytes.Buffer
	if code := cli.New(cli.BuildInfo{Version: "dev"}, &out, &errb).Main(args); code != cli.ExitOK {
		return "", fmt.Errorf("brench %s: exit %d: %s", strings.Join(args, " "), code, errb.String())
	}
	return out.String(), nil
}

// build returns every generated file, keyed by its slash path under packaging/.
func build() (map[string][]byte, error) {
	files := map[string][]byte{}
	main, err := run("help")
	if err != nil {
		return nil, err
	}
	glossary, err := run("help", "glossary")
	if err != nil {
		return nil, err
	}
	// brench help TOPIC pages (stages, slo, ...), one section each
	var topics string
	for _, t := range []string{"stages", "slo", "checks", "data", "metrics", "baseline", "trends"} {
		text, err := run("help", t)
		if err != nil {
			return nil, err
		}
		topics += section("TOPIC: "+strings.ToUpper(t), text)
	}
	var see []string
	for _, p := range pages {
		see = append(see, "brench-"+p.cmd)
	}
	files["man/brench.1"] = page("brench", "honest HTTP benchmarks from your terminal, your CI and your browser",
		main, section("TERMS", glossary)+topics+exitCodes+filesSection, see)
	for _, p := range pages {
		help, err := run("help", p.cmd)
		if err != nil {
			return nil, err
		}
		files["man/brench-"+p.cmd+".1"] = page("brench-"+p.cmd, p.summary, help, "", []string{"brench"})
	}
	for _, c := range completions {
		s, err := run("completion", c.shell)
		if err != nil {
			return nil, err
		}
		files["completions/"+c.file] = []byte(s)
	}
	return files, nil
}

const exitCodes = `.SH EXIT STATUS
.TP
.B 0
the run finished and every assertion passed (or there were none)
.TP
.B 1
the run finished but at least one assertion (\-\-slo, gate) failed
.TP
.B 2
bad flags, a bad config file or a target the safety rules block
.TP
.B 3
the run could not start or aborted, or an output file could not be written
.TP
.B 130
stopped with Ctrl\-C; the partial report is still printed and written
`

const filesSection = `.SH SAFETY
Only benchmark systems you own or have permission to test. Private and loopback
addresses are blocked unless you pass \fB\-\-allow\-private\fR. brench sends no
telemetry; \fBbrench version \-\-check\fR is the only update check and runs only
when you ask.
.SH DOCUMENTATION
https://github.com/samanx10/brench and the guides in its docs/ directory.
`

// page renders one man page: NAME, the help text verbatim as DESCRIPTION,
// any extra sections, and SEE ALSO.
func page(name, summary, help, extra string, see []string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, ".\\\" Generated by scripts/mangen from `brench help`. DO NOT EDIT.\n")
	fmt.Fprintf(&b, ".TH %s 1 \"\" \"brench\" \"User Commands\"\n", strings.ToUpper(strings.ReplaceAll(name, "-", "\\-")))
	fmt.Fprintf(&b, ".SH NAME\n%s \\- %s\n", escape(name), escape(summary))
	b.WriteString(section("DESCRIPTION", help))
	b.WriteString(extra)
	refs := make([]string, len(see))
	for i, s := range see {
		refs[i] = ".BR " + escape(s) + " (1)"
	}
	b.WriteString(".SH SEE ALSO\n" + strings.Join(refs, ",\n") + "\n")
	return []byte(b.String())
}

// section puts preformatted help text under a heading, as it prints in a
// terminal.
func section(title, text string) string {
	var b strings.Builder
	fmt.Fprintf(&b, ".SH %s\n.nf\n", title)
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		b.WriteString(escape(line) + "\n")
	}
	b.WriteString(".fi\n")
	return b.String()
}

// escape makes text literal in roff: backslashes and hyphens escaped (so flags
// copy-paste as ASCII), and a leading dot or quote cannot start a request.
func escape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\e`)
	s = strings.ReplaceAll(s, "-", `\-`)
	if strings.HasPrefix(s, ".") || strings.HasPrefix(s, "'") {
		s = `\&` + s
	}
	return s
}

func stale(files map[string][]byte) []string {
	var out []string
	for name, want := range files {
		got, err := os.ReadFile(filepath.FromSlash(outDir + "/" + name))
		if err != nil || !bytes.Equal(got, want) {
			out = append(out, outDir+"/"+name)
		}
	}
	for _, dir := range []string{"man", "completions"} {
		entries, _ := os.ReadDir(filepath.Join(outDir, dir))
		for _, e := range entries {
			if _, ok := files[dir+"/"+e.Name()]; !ok {
				out = append(out, outDir+"/"+dir+"/"+e.Name()+" (no longer generated)")
			}
		}
	}
	sort.Strings(out)
	return out
}

func write(files map[string][]byte) error {
	for _, dir := range []string{"man", "completions"} {
		entries, _ := os.ReadDir(filepath.Join(outDir, dir))
		for _, e := range entries {
			if _, ok := files[dir+"/"+e.Name()]; !ok {
				if err := os.Remove(filepath.Join(outDir, dir, e.Name())); err != nil {
					return err
				}
			}
		}
	}
	for name, b := range files {
		dst := filepath.FromSlash(outDir + "/" + name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
