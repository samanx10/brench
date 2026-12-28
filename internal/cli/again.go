package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/samanx10/brench/internal/importer"
	"github.com/samanx10/brench/internal/trend"
)

// chdir is os.Chdir; tests replace it.
var chdir = os.Chdir

// again is `brench again [RUN] [flags]`.
func (a *App) again(args []string) int {
	for _, x := range args {
		if isHelpArg(x) {
			a.showHelp(againHelp)
			return ExitOK
		}
	}
	ref := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		ref, args = args[0], args[1:]
	}
	storePath := "\x00"
	var overrides []string
	for i := 0; i < len(args); i++ {
		name, val, hasVal := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		if strings.HasPrefix(args[i], "-") && (name == "history" || name == "store-path") {
			if !hasVal {
				if i+1 >= len(args) {
					fmt.Fprintf(a.stderr, "brench: --%s needs a history file\n", name)
					return ExitUsage
				}
				i++
				val = args[i]
			}
			storePath = val
			continue
		}
		overrides = append(overrides, args[i])
	}
	path, err := a.historyFile(storePath)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	entries, err := loadRunLog(path)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	i := -1
	if ref != "" {
		if i, err = findRun(entries, ref); err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", err)
			return ExitUsage
		}
		if len(entries[i].Meta.Args) == 0 {
			fmt.Fprintf(a.stderr, "brench: run %s has no saved command line (it came from brench serve, brench mcp or an older brench): brench again repeats runs started from the command line\n", ref)
			return ExitUsage
		}
	} else {
		for j, e := range entries {
			if len(e.Meta.Args) > 0 {
				i = j
				break
			}
		}
		if i < 0 {
			fmt.Fprintf(a.stderr, "brench: no run in %s has a saved command line yet: brench run saves one with each run\n", path)
			return ExitUsage
		}
		if i > 0 {
			a.printWrapped(a.stderr, fmt.Sprintf("note: the newest run (%s) was not started from the command line; repeating %s", trend.ShortID(entries[0].Run.Test.ID), trend.ShortID(entries[i].Run.Test.ID)))
		}
	}
	e := entries[i]
	if e.Meta.Stdin {
		fmt.Fprintln(a.stderr, "brench: that run read its input from stdin, which is not saved: run the command again with the input")
		return ExitUsage
	}
	cmdArgs, err := againArgs(e.Meta, overrides)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if dir := e.Meta.Dir; dir != "" {
		if wd, err := os.Getwd(); err == nil && !samePath(wd, dir) {
			if st, err := os.Stat(dir); err == nil && st.IsDir() && chdir(dir) == nil {
				defer func() { _ = chdir(wd) }()
				a.printWrapped(a.stderr, "again: in "+dir+" (where that run started)")
			} else {
				a.printWrapped(a.stderr, fmt.Sprintf("note: %s (where that run started) is gone; running from here", dir))
			}
		}
	}
	shown, _, _ := redactArgs(cmdArgs)
	a.printWrapped(a.stderr, fmt.Sprintf("again: brench %s  (compared with run %s)", joinArgs(shown), trend.ShortID(e.Run.Test.ID)))
	prev := e.Run
	return a.withPrevious(&prev, func() int { return a.Main(cmdArgs) })
}

// againArgs is the saved command line with the overrides added: flags
// whose saved value was a secret are dropped when an override gives them
// again; a secret the overrides do not give is an error that says which
// flag to pass.
func againArgs(m runMeta, overrides []string) ([]string, error) {
	args := append([]string(nil), m.Args...)
	given := flagsGiven(overrides)
	var missing, hints []string
	curl := len(args) > 0 && args[0] == "curl"
	for _, r := range m.Redacted {
		switch {
		case curl || r == "URL" || strings.HasPrefix(r, requestItemNote):
			return nil, fmt.Errorf("that run's command held a secret (%s), which is never saved: run the full command again", strings.Join(m.Redacted, ", "))
		case strings.HasPrefix(r, "-H "):
			name := strings.TrimPrefix(r, "-H ")
			if !given.header[strings.ToLower(name)] {
				missing = append(missing, "-H "+name)
				hints = append(hints, fmt.Sprintf("-H %q", name+": ..."))
				continue
			}
			args = dropFlag(args, func(n, v string) bool {
				h, _, _ := strings.Cut(v, ":")
				return (n == "H" || n == "header") && strings.EqualFold(strings.TrimSpace(h), name)
			})
		default:
			name := strings.TrimLeft(r, "-")
			alts := flagAliases(name)
			ok := false
			for _, n := range alts {
				if given.flag[n] {
					ok = true
				}
			}
			if !ok {
				missing = append(missing, r)
				hints = append(hints, againHint(r))
				continue
			}
			args = dropFlag(args, func(n, v string) bool {
				for _, x := range alts {
					if n == x {
						return v == redactedValue
					}
				}
				return false
			})
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("that run used %s, which brench never saves: pass it again, for example brench again %s", strings.Join(missing, " and "), strings.Join(hints, " "))
	}
	return insertOverrides(dropOverridden(args, overrides), overrides), nil
}

// dropOverridden removes the saved flags that an override gives again, so
// brench again -d 5s repeated twice runs "... -d 5s", not "... -d 1s -d 5s
// -d 5s": the command shown and saved stays the one that ran. Repeatable
// flags (-H, --check, --slo, ...) are kept and added to. Only brench run
// flags are matched; flags of ws, grpc and the curl command are left alone.
func dropOverridden(args, overrides []string) []string {
	var o runOptions
	fs, canon := newRunFlags(&o)
	isBool := func(name string) bool {
		f := fs.Lookup(name)
		b, ok := f.Value.(interface{ IsBoolFlag() bool })
		return ok && b.IsBoolFlag()
	}
	repeatable := func(name string) bool {
		switch fs.Lookup(name).Value.(type) {
		case *stringList, *headerList:
			return true
		}
		return false
	}
	over := map[string]bool{}
	for _, x := range overrides {
		if !strings.HasPrefix(x, "-") || x == "-" || x == "--" {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(x, "-"), "=")
		if c, ok := canon[name]; ok && !repeatable(name) {
			over[c] = true
		}
	}
	if len(over) == 0 {
		return args
	}
	curl := len(args) > 0 && args[0] == "curl"
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		x := args[i]
		if x == "--" || (curl && i > 0 && importer.IsCurlWord(x)) {
			return append(out, args[i:]...)
		}
		if strings.HasPrefix(x, "-") && x != "-" {
			name, _, hasVal := strings.Cut(strings.TrimLeft(x, "-"), "=")
			c, known := canon[name]
			takesValue := known && !hasVal && !isBool(name) && i+1 < len(args)
			switch {
			case known && over[c]:
				if takesValue {
					i++
				}
				continue
			case takesValue:
				out = append(out, x, args[i+1])
				i++
				continue
			}
		}
		out = append(out, x)
	}
	return out
}

// againHint is how to give a redacted flag again.
func againHint(flagName string) string {
	switch flagName {
	case "--bearer":
		return `--bearer "$TOKEN"`
	case "-u", "--basic-auth", "--user":
		return `-u "$USER:$PASSWORD"`
	case "-b", "--body":
		return "-b @body.json"
	}
	return flagName + " ..."
}

// flagAliases are the names of one flag (-u, --user, --basic-auth).
func flagAliases(name string) []string {
	var o runOptions
	_, canon := newRunFlags(&o)
	c, ok := canon[name]
	if !ok {
		switch name {
		case "message":
			return []string{"message", "message-file"}
		case "data":
			return []string{"data", "data-file"}
		}
		return []string{name}
	}
	var out []string
	for n, cn := range canon {
		if cn == c {
			out = append(out, n)
		}
	}
	if c == "body" {
		out = append(out, "body-file")
	}
	return out
}

type givenFlags struct {
	flag   map[string]bool
	header map[string]bool // lower-cased -H names
}

// flagsGiven lists the flags (and -H header names) in args.
func flagsGiven(args []string) givenFlags {
	g := givenFlags{flag: map[string]bool{}, header: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") || args[i] == "-" {
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		g.flag[name] = true
		if (name == "H" || name == "header") && !hasVal && i+1 < len(args) {
			val = args[i+1]
		}
		if name == "H" || name == "header" {
			h, _, _ := strings.Cut(val, ":")
			g.header[strings.ToLower(strings.TrimSpace(h))] = true
		}
	}
	return g
}

// dropFlag removes each flag (with its value) that match accepts.
func dropFlag(args []string, match func(name, value string) bool) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			return append(out, args[i:]...)
		}
		if strings.HasPrefix(args[i], "-") && args[i] != "-" {
			name, val, hasVal := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
			if !hasVal && i+1 < len(args) {
				if match(name, args[i+1]) {
					i++
					continue
				}
			} else if hasVal && match(name, val) {
				continue
			}
		}
		out = append(out, args[i])
	}
	return out
}

// insertOverrides adds the overrides where they win: after the saved flags
// (a later flag beats an earlier one), before a "--" or, for brench curl,
// before the curl command.
func insertOverrides(args, overrides []string) []string {
	if len(overrides) == 0 {
		return args
	}
	if len(args) > 0 && args[0] == "curl" {
		for i := 1; i < len(args); i++ {
			if args[i] == "--" || importer.IsCurlWord(args[i]) {
				out := append(append([]string(nil), args[:i]...), overrides...)
				return append(out, args[i:]...)
			}
		}
	}
	return insertFlags(args, overrides...)
}
