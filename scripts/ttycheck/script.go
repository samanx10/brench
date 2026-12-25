package main

// ttycheck script drives an interactive command (brench init, a prompt, a
// wizard) in the same pseudo-console: it waits for text, types keys, and
// checks what the terminal showed.
//
//	go run . script -cols 60,120 -steps init.steps -out shots -name init -- brench.exe init
//
// A steps file has one step per line (blank lines and # comments skipped):
//
//	expect TEXT       wait until TEXT appears after the previous match
//	send KEYS         type KEYS; {enter} {up} {down} {left} {right} {tab}
//	                  {bs} {esc} {ctrl-c} {ctrl-d} {ctrl-z} are keys
//	sleep DURATION    pause
//	exit              wait for the command to exit
//
// Each width prints a PASS/FAIL block: every expect matched in time, the exit
// code (-want-exit), lines wider than the terminal (only reported: a long
// prompt may wrap on purpose) and colour sequences (-want-color yes|no, for
// NO_COLOR checks). <name>-<cols>-final.txt keeps the emulated transcript.

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type step struct {
	op, arg string
	line    int
}

var keyNames = map[string]string{
	"enter": "\r", "up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D",
	"tab": "\t", "bs": "\x7f", "esc": "\x1b", "ctrl-c": "\x03", "ctrl-d": "\x04", "ctrl-z": "\x1a",
}

// keys turns "abc{enter}" into the bytes a terminal sends.
func keys(s string) (string, error) {
	var b strings.Builder
	for s != "" {
		i := strings.IndexByte(s, '{')
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		j := strings.IndexByte(s[i:], '}')
		if j < 0 {
			return "", fmt.Errorf("unclosed { in %q", s)
		}
		k, ok := keyNames[s[i+1:i+j]]
		if !ok {
			return "", fmt.Errorf("unknown key {%s}", s[i+1:i+j])
		}
		b.WriteString(k)
		s = s[i+j+1:]
	}
	return b.String(), nil
}

func parseSteps(text string) ([]step, error) {
	var out []step
	sc := bufio.NewScanner(strings.NewReader(text))
	n := 0
	for sc.Scan() {
		n++
		l := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(l) == "" || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		op, arg, _ := strings.Cut(strings.TrimLeft(l, " \t"), " ")
		switch op {
		case "expect", "send":
			if arg == "" && op == "expect" {
				return nil, fmt.Errorf("line %d: expect needs text", n)
			}
			if op == "send" {
				if _, err := keys(arg); err != nil {
					return nil, fmt.Errorf("line %d: %w", n, err)
				}
			}
		case "sleep":
			if _, err := time.ParseDuration(arg); err != nil {
				return nil, fmt.Errorf("line %d: %w", n, err)
			}
		case "exit":
		default:
			return nil, fmt.Errorf("line %d: unknown step %q", n, op)
		}
		out = append(out, step{op, arg, n})
	}
	return out, nil
}

// ansiRE matches CSI, OSC and two-byte escape sequences.
var ansiRE = regexp.MustCompile("\x1b\\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)|\x1b[@-Z\\\\-_]")

// colorRE matches an SGR sequence that sets a colour (30-38, 40-48, 90-107).
var colorRE = regexp.MustCompile("\x1b\\[(?:[0-9]*;)*(?:3[0-8]|4[0-8]|9[0-7]|10[0-7])(?:;[0-9]*)*m")

// plain is the rendered stream without escape sequences and line breaks, so
// an expect matches text conhost split across a repaint or a wrapped line.
func plain(b []byte) string {
	s := ansiRE.ReplaceAllString(string(b), "")
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

func cmdScript(args []string) error {
	fs := flag.NewFlagSet("script", flag.ExitOnError)
	var c common
	c.register(fs)
	stepsFile := fs.String("steps", "", "steps file (see the top of script.go)")
	expectTimeout := fs.Duration("expect-timeout", 15*time.Second, "how long one expect waits")
	wantExit := fs.Int("want-exit", -1, "exit code the command must end with (-1: any)")
	wantColor := fs.String("want-color", "", "yes or no: whether colour sequences must appear (empty: not checked)")
	var envs multiFlag
	fs.Var(&envs, "env", "NAME=VALUE for the command (repeatable); NAME= unsets it")
	dir := fs.String("dir", "", "working directory for the command")
	fs.Parse(args)
	cmd := fs.Args()
	if len(cmd) == 0 || *stepsFile == "" {
		return fmt.Errorf("script needs -steps FILE and a command after --")
	}
	text, err := os.ReadFile(*stepsFile)
	if err != nil {
		return err
	}
	steps, err := parseSteps(string(text))
	if err != nil {
		return err
	}
	ws, err := c.widths()
	if err != nil {
		return err
	}
	for _, e := range envs {
		k, v, _ := strings.Cut(e, "=")
		if v == "" {
			os.Unsetenv(k)
		} else {
			os.Setenv(k, v)
		}
	}
	if *dir != "" {
		if err := os.Chdir(*dir); err != nil {
			return err
		}
	}
	failed := 0
	for _, w := range ws {
		if !runScript(cmd, steps, w, &c, *expectTimeout, *wantExit, *wantColor) {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d widths failed", failed, len(ws))
	}
	return nil
}

func runScript(cmd []string, steps []step, cols int, c *common, expectTimeout time.Duration, wantExit int, wantColor string) bool {
	s, err := startPTY(cmd, cols, c.rows)
	if err != nil {
		fmt.Printf("== %d x %d: FAIL\n  start: %v\n", cols, c.rows, err)
		return false
	}
	var problems []string
	pos := 0 // where the next expect starts looking in the plain text
	exited := false
run:
	for _, st := range steps {
		switch st.op {
		case "expect":
			deadline := time.Now().Add(expectTimeout)
			for {
				p := plain(s.output())
				if i := strings.Index(p[min(pos, len(p)):], st.arg); i >= 0 {
					pos += i + len(st.arg)
					break
				}
				if exited || time.Now().After(deadline) {
					problems = append(problems, fmt.Sprintf("line %d: %q did not appear", st.line, st.arg))
					break run
				}
				exited = s.wait(50 * time.Millisecond)
			}
		case "send":
			k, _ := keys(st.arg)
			s.send([]byte(k))
		case "sleep":
			d, _ := time.ParseDuration(st.arg)
			time.Sleep(d)
		case "exit":
			if !s.wait(expectTimeout) {
				problems = append(problems, fmt.Sprintf("line %d: still running after %s", st.line, expectTimeout))
				break run
			}
			exited = true
		}
	}
	capt, err := s.finish()
	if err != nil {
		problems = append(problems, err.Error())
	}
	t := newVT(cols, c.rows)
	t.Write(capt.out)
	transcript := strings.Join(t.back, "\n") + "\n" + t.Text()
	colors := len(colorRE.FindAll(capt.out, -1))

	exitOK := wantExit == -1 || capt.exitCode == wantExit
	if !exitOK {
		problems = append(problems, fmt.Sprintf("exit %d, want %d", capt.exitCode, wantExit))
	}
	switch wantColor {
	case "no":
		if colors > 0 {
			problems = append(problems, fmt.Sprintf("%d colour sequences, want none", colors))
		}
	case "yes":
		if colors == 0 {
			problems = append(problems, "no colour sequences")
		}
	}
	ok := len(problems) == 0
	fmt.Printf("== %d x %d: %s\n", cols, c.rows, map[bool]string{true: "PASS", false: "FAIL"}[ok])
	fmt.Printf("  steps: %d; exit %d; %d wrapped lines, widest %d of %d; %d colour sequences\n",
		len(steps), capt.exitCode, t.wraps, t.widest, cols, colors)
	for _, p := range problems {
		fmt.Printf("  FAIL %s\n", p)
	}
	if c.out != "" {
		base := filepath.Join(c.out, fmt.Sprintf("%s-%d", c.name, cols))
		os.MkdirAll(c.out, 0o755)
		os.WriteFile(base+".ansi", redactTitles(capt.out), 0o644)
		os.WriteFile(base+"-final.txt", []byte(transcript), 0o644)
		fmt.Printf("  transcript: %s-final.txt\n", base)
	}
	return ok
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }
