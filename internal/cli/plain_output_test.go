package cli

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var sgrRE = regexp.MustCompile("\x1b\\[[0-9;]*m")

// Output that is not an interactive terminal, or where colour is turned
// off, must be clean: no escape sequences and no "\r" redraws, on stdout and
// stderr, in every case a script, a log or CI reads.
func TestPlainOutputHasNoEscapes(t *testing.T) {
	srv := target(t)
	dir := t.TempDir()
	cases := []struct {
		name string
		tty  bool // stdout and stderr look like terminals
		dumb bool // TERM=dumb: a terminal that cannot redraw
		env  map[string]string
		args []string
	}{
		{"pipe", false, false, nil, []string{"run", srv.URL, "--allow-private", "-c", "2", "-d", "1s"}},
		{"pipe quiet", false, false, nil, []string{"run", srv.URL, "--allow-private", "-c", "2", "-d", "1s", "-q"}},
		{"NO_COLOR on a terminal", true, false, map[string]string{"NO_COLOR": "1"}, []string{"run", srv.URL, "--allow-private", "-c", "2", "-d", "1s", "--no-live"}},
		{"--no-color on a terminal", true, false, nil, []string{"run", srv.URL, "--allow-private", "-c", "2", "-d", "1s", "--no-color", "--no-live"}},
		{"TERM=dumb", true, true, map[string]string{"TERM": "dumb"}, []string{"run", srv.URL, "--allow-private", "-c", "2", "-d", "1s"}},
		{"GitHub Actions", false, false, map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_STEP_SUMMARY": filepath.Join(dir, "summary.md"), "GITHUB_OUTPUT": filepath.Join(dir, "out")},
			[]string{"run", srv.URL, "--allow-private", "-c", "2", "-d", "1s", "--slo", "p99<0.0001ms"}},
		{"vs pipe", false, false, nil, []string{"vs", srv.URL, srv.URL, "--allow-private", "--rounds", "2", "--round", "1s"}},
		{"usage error", false, false, nil, []string{"run", srv.URL, "--concurency", "2"}},
		{"help", false, false, nil, []string{"help", "run"}},
		{"init --yes", false, false, nil, []string{"init", "--yes", srv.URL, "-o", filepath.Join(dir, "b.yaml")}},
	}
	for _, c := range cases {
		a, out, errb, _ := testApp(t)
		tty := c.tty
		a.isTTY = func(io.Writer) bool { return tty }
		env := c.env
		a.getenv = func(k string) string {
			if k == "COLUMNS" && tty {
				return "80"
			}
			return env[k]
		}
		a.Main(c.args)
		for stream, s := range map[string]string{"stdout": out.String(), "stderr": errb.String()} {
			if tty && !c.dumb {
				// a terminal may redraw the progress line in place, but
				// without colour
				if m := sgrRE.FindStringIndex(s); m != nil {
					t.Errorf("%s: %s has a colour sequence near %q", c.name, stream, s[max(0, m[0]-40):min(len(s), m[1]+20)])
				}
				continue
			}
			if strings.Contains(s, "\x1b") || strings.Contains(s, "\r") {
				i := strings.IndexAny(s, "\x1b\r")
				t.Errorf("%s: %s has an escape or \\r near %q", c.name, stream, s[max(0, i-40):min(len(s), i+20)])
			}
		}
		if c.name == "GitHub Actions" {
			if !strings.Contains(errb.String(), "::error title=brench SLO::") {
				t.Errorf("GitHub Actions: no ::error annotation in %q", errb.String())
			}
			if b, err := os.ReadFile(filepath.Join(dir, "summary.md")); err != nil || strings.Contains(string(b), "\x1b") {
				t.Errorf("GitHub Actions: step summary %v %q", err, b)
			}
		}
	}
}
