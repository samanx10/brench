package cli

import (
	"fmt"
	"strings"
	"testing"
)

// helpPages is every help page a user can open, by the command its examples
// start with.
func helpPages() map[string]string {
	pages := commandHelp()
	delete(pages, "help")
	delete(pages, "demo")
	// commandHelp appends run's flags to some pages for completion; the
	// examples are in the page itself.
	pages["gate"], pages["vs"], pages["curl"], pages["ws"], pages["grpc"] = gateHelp, vsHelp, curlHelp, wsHelp, grpcHelp
	for name, page := range featureTopics {
		if name != "check" {
			pages["topic:"+name] = page
		}
	}
	pages["main"] = mainHelp
	return pages
}

// examplesOf returns the command lines under a page's "Examples:" heading:
// continuation lines joined, the description column cut off.
func examplesOf(page string) []string {
	_, rest, ok := strings.Cut(page, "\nExamples:\n")
	if !ok {
		return nil
	}
	var out []string
	cont := false
	for _, l := range strings.Split(rest, "\n") {
		if strings.TrimSpace(l) == "" || !strings.HasPrefix(l, "  ") {
			break
		}
		t := strings.TrimSpace(l)
		if cont {
			out[len(out)-1] += " " + strings.TrimSuffix(t, "\\")
		} else if strings.HasPrefix(t, "brench ") {
			out = append(out, strings.TrimSuffix(t, "\\"))
		} else if _, cmd, ok := strings.Cut(t, " -- brench "); ok {
			out = append(out, "brench "+cmd) // claude mcp add brench -- brench mcp ...
		} else {
			continue // the description of the previous line, wrapped
		}
		cont = strings.HasSuffix(t, "\\")
	}
	return out
}

// shellWords splits a command line like a POSIX shell would for these
// examples: quotes, and the command ends at a run of two spaces (the
// description column), a redirection or a pipe.
func shellWords(t *testing.T, line string) []string {
	var words []string
	var cur strings.Builder
	has := false
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote, has = c, true
		case c == ' ':
			if has {
				words = append(words, cur.String())
				cur.Reset()
				has = false
			}
			if i+1 < len(line) && line[i+1] == ' ' {
				return words // description column
			}
		case c == '>' || c == '|' || c == '<':
			return words
		default:
			cur.WriteByte(c)
			has = true
		}
	}
	if quote != 0 {
		t.Fatalf("unclosed quote in %q", line)
	}
	if has {
		words = append(words, cur.String())
	}
	return words
}

// Every page has examples, and every example parses: the command exists,
// each flag is one the command takes and has a valid value. Nothing runs.
func TestHelpExamplesParse(t *testing.T) {
	noExamples := map[string]bool{"agent": false}
	for name, page := range helpPages() {
		exs := examplesOf(page)
		if len(exs) == 0 && !noExamples[name] {
			t.Errorf("%s: help has no Examples section", name)
			continue
		}
		for _, ex := range exs {
			words := shellWords(t, ex)
			if len(words) < 2 || words[0] != "brench" {
				t.Errorf("%s: example %q does not start with brench", name, ex)
				continue
			}
			if err := parseExample(words[1:]); err != nil {
				t.Errorf("%s: example %q: %v", name, ex, err)
			}
		}
	}
}

// parseExample parses an example's arguments with the command's own parser
// where there is one that runs nothing, else checks its flags against the
// command's help page.
func parseExample(args []string) error {
	cmd := args[0]
	rest := args[1:]
	if strings.Contains(cmd, "://") || strings.HasPrefix(cmd, "-") {
		cmd, rest = "run", args
	}
	switch cmd {
	case "run":
		if hasFlag(rest, "--agents") {
			return flagsDocumented("run", rest)
		}
		_, rest, err := takeLoopFlags(rest, false, nil) // --watch, --exec, --no-save
		if err != nil {
			return err
		}
		_, err = parseRunArgs(rest)
		return err
	case "gate":
		_, err := parseGateArgs(rest)
		return err
	case "init":
		if _, _, tmpl := takeTemplateFlag(rest); tmpl || (len(rest) > 0 && rest[0] == "ci") {
			return flagsDocumented("init", rest)
		}
		_, err := parseInitArgs(rest)
		return err
	case "report":
		_, err := parseReportArgs(rest)
		return err
	case "quickstart", "demo":
		_, err := parseQuickstart(rest)
		return err
	case "help":
		if len(rest) == 1 {
			if _, ok := commandHelp()[rest[0]]; ok {
				return nil
			}
			if _, ok := featureTopics[rest[0]]; ok || rest[0] == "glossary" {
				return nil
			}
		}
		return fmt.Errorf("no help page %v", rest)
	}
	if _, ok := commandHelp()[cmd]; !ok {
		return fmt.Errorf("unknown command %q", cmd)
	}
	return flagsDocumented(cmd, rest)
}

func hasFlag(args []string, f string) bool {
	for _, a := range args {
		if a == f || strings.HasPrefix(a, f+"=") {
			return true
		}
	}
	return false
}

// flagsDocumented: every -x / --flag in args is listed on cmd's help page.
func flagsDocumented(cmd string, args []string) error {
	known := map[string]bool{"--help": true, "-h": true}
	for _, f := range helpFlags(commandHelp()[cmd]) {
		known[f] = true
	}
	for _, a := range args {
		if a == "--" {
			return nil // brench curl -- curl ...: the rest is curl's
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		name, _, _ := strings.Cut(a, "=")
		if !known[name] {
			return fmt.Errorf("flag %s is not on the %s help page", name, cmd)
		}
	}
	return nil
}

// ws, grpc and llm group their flags like run (Basics, Load shape, Output,
// Safety) instead of one long "Flags:" list.
func TestProtocolHelpIsGrouped(t *testing.T) {
	for name, help := range map[string]string{"ws": wsHelp, "grpc": grpcHelp, "llm": llmHelp} {
		if strings.Contains(help, "\nFlags:\n") {
			t.Errorf("%s help still has one Flags: list", name)
		}
		for _, h := range []string{"\nBasics (", "\nLoad shape:\n", "\nOutput:\n", "\nSafety:\n"} {
			if !strings.Contains(help, h) {
				t.Errorf("%s help has no %q group", name, strings.TrimSpace(h))
			}
		}
	}
}
