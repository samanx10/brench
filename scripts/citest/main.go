// Command citest runs `go test -json` with the given arguments and prints what
// plain `go test` would (one line per package, the output of failing tests),
// then a short list of the failures. On GitHub Actions (GITHUB_ACTIONS=true)
// each failing test also becomes an annotation with its name and first lines
// of output: annotations are public through the check-runs API, logs are not,
// so a red job can be read without signing in.
//
//	go run ./scripts/citest -short -count=1 ./...
//	go run ./scripts/citest -level warning -- -count=1 ./...
//
// The exit status is go test's.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// event is one line of `go test -json` (cmd/test2json).
type event struct {
	Action     string
	Package    string
	Test       string
	Output     string
	ImportPath string // build-output / build-fail
}

type failure struct {
	pkg, test string
	lines     []string
}

// maxLines bounds each annotation: the first lines name the assertion.
const maxLines = 20

func main() {
	// Only -level is ours; everything else goes to go test as written.
	level, args := "error", os.Args[1:]
	if len(args) > 1 && (args[0] == "-level" || args[0] == "--level") {
		level, args = args[1], args[2:]
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	switch level {
	case "error", "warning", "notice":
	default:
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/citest [-level error|warning|notice] [--] <go test arguments>")
		os.Exit(2)
	}
	cmd := exec.Command("go", append([]string{"test", "-json"}, args...)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintln(os.Stderr, "citest:", err)
		os.Exit(2)
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "citest:", err)
		os.Exit(2)
	}
	fails := summarize(out, os.Stdout)
	err = cmd.Wait()
	report(os.Stdout, fails, level, os.Getenv("GITHUB_ACTIONS") == "true")
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		os.Exit(exit.ExitCode())
	case err != nil:
		fmt.Fprintln(os.Stderr, "citest:", err)
		os.Exit(2)
	case len(fails) > 0:
		os.Exit(1) // go test exited 0 but reported a failure: never hide it
	}
}

// summarize reads test2json events from r and writes the plain go test view
// to w: package result lines, and the buffered output of each failing test
// or package. Lines that are not JSON (a crash before test2json) pass through.
func summarize(r io.Reader, w io.Writer) []failure {
	buf := map[string][]string{} // pkg + "\x00" + test -> output lines
	var fails []failure
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var e event
		if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &e) != nil {
			fmt.Fprintf(w, "%s\n", line)
			continue
		}
		if e.Package == "" {
			// "pkg [pkg.test]": the build of pkg's test binary.
			e.Package, _, _ = strings.Cut(e.ImportPath, " ")
		}
		key := e.Package + "\x00" + e.Test
		switch e.Action {
		case "output", "build-output":
			// go test also writes build output to stderr: buffer it only.
			buf[key] = append(buf[key], strings.TrimRight(e.Output, "\r\n"))
		case "fail", "build-fail":
			lines := buf[key]
			delete(buf, key)
			if e.Test != "" {
				fmt.Fprintln(w, strings.Join(lines, "\n"))
				fails = append(fails, failure{e.Package, e.Test, testLines(lines)})
				continue
			}
			// The package line ("FAIL pkg 1.2s"), and its own output when no
			// test failed (a panic outside a test, a timeout, a build error).
			if !hasFailIn(fails, e.Package) {
				fmt.Fprintln(w, strings.Join(lines, "\n"))
				fails = append(fails, failure{e.Package, "", testLines(lines)})
			} else if len(lines) > 0 {
				fmt.Fprintln(w, lines[len(lines)-1])
			}
		case "pass", "skip":
			if e.Test == "" && len(buf[key]) > 0 {
				lines := buf[key]
				fmt.Fprintln(w, lines[len(lines)-1]) // "ok pkg 1.2s" / "? pkg [no test files]"
			}
			delete(buf, key)
		}
	}
	return fails
}

// testLines drops go test's framing (=== RUN, --- FAIL, PASS/FAIL lines) and
// keeps at most maxLines lines of what the test printed.
func testLines(lines []string) []string {
	var keep []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || t == "FAIL" || t == "PASS" || strings.HasPrefix(t, "=== ") ||
			strings.HasPrefix(t, "--- PASS") || strings.HasPrefix(t, "--- SKIP") {
			continue
		}
		keep = append(keep, l)
		if len(keep) == maxLines {
			keep = append(keep, "...")
			break
		}
	}
	return keep
}

func hasFailIn(fails []failure, pkg string) bool {
	for _, f := range fails {
		if f.pkg == pkg {
			return true
		}
	}
	return false
}

// report prints the failures last, where a reader of the log looks first.
// A parent test fails with its subtest: only the deepest failures are kept.
func report(w io.Writer, fails []failure, level string, annotate bool) {
	var leaves []failure
	for _, f := range fails {
		parent := false
		for _, g := range fails {
			if g.pkg == f.pkg && f.test != "" && strings.HasPrefix(g.test, f.test+"/") {
				parent = true
				break
			}
		}
		if !parent {
			leaves = append(leaves, f)
		}
	}
	if len(leaves) == 0 {
		return
	}
	sort.SliceStable(leaves, func(i, j int) bool { return leaves[i].pkg < leaves[j].pkg })
	fmt.Fprintf(w, "\n%d failing:\n", len(leaves))
	for _, f := range leaves {
		name := f.pkg
		if f.test != "" {
			name = f.test + " (" + f.pkg + ")"
		}
		fmt.Fprintln(w, "  "+name)
		if annotate {
			fmt.Fprintf(w, "::%s title=%s::%s\n", level, escape(name, true), escape(strings.Join(f.lines, "\n"), false))
		}
	}
}

// escape encodes a workflow-command value
// (https://github.com/actions/toolkit/blob/main/packages/core/src/command.ts).
func escape(s string, property bool) string {
	s = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
	if property {
		s = strings.NewReplacer(":", "%3A", ",", "%2C").Replace(s)
	}
	if s == "" {
		s = "failed (no output)"
	}
	return s
}
