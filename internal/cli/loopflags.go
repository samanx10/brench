package cli

import (
	"os"
	"strings"
	"time"
)

// loopOptions are the dev-loop flags brench run (and curl, ws, grpc) takes
// before its run flags are parsed: --watch, --no-save and the --exec family.
// They wrap a run rather than shape it, so they are taken out of the
// arguments first (takeLoopFlags) and gate never sees them.
type loopOptions struct {
	watch      bool
	watchPaths []string
	noSave     bool

	exec        string        // --exec CMD: start the server under test
	execA       string        // brench vs --exec-a
	execB       string        // brench vs --exec-b
	waitFor     string        // --wait-for host:port|URL
	execTimeout time.Duration // --exec-timeout: how long to wait for readiness
	execLog     string        // --exec-log FILE

	set map[string]bool
}

// defaultExecTimeout is how long --exec waits for the server to be ready.
const defaultExecTimeout = 60 * time.Second

// loopBoolFlags and loopValueFlags are the loop flags without and with a
// value (--watch takes optional paths, see takeLoopFlags).
var (
	loopBoolFlags  = map[string]bool{"watch": true, "no-save": true}
	loopValueFlags = map[string]bool{"exec": true, "exec-a": true, "exec-b": true, "wait-for": true, "exec-timeout": true, "exec-log": true}
)

// loopFlagNames are every loop flag, for "did you mean" and for the
// commands that refuse them.
var loopFlagNames = []string{"watch", "no-save", "exec", "exec-a", "exec-b", "wait-for", "exec-timeout", "exec-log"}

// takeLoopFlags removes the loop flags from args. vs allows --exec-a and
// --exec-b; run does not. isName reports whether a word is a benchmark
// name, which --watch must not take as a path.
func takeLoopFlags(args []string, vs bool, isName func(string) bool) (loopOptions, []string, error) {
	o := loopOptions{execTimeout: defaultExecTimeout, set: map[string]bool{}}
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			rest = append(rest, arg)
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		switch {
		case name == "watch":
			o.watch, o.set["watch"] = true, true
			if hasVal {
				for _, p := range strings.Split(val, ",") {
					if p = strings.TrimSpace(p); p != "" {
						o.watchPaths = append(o.watchPaths, p)
					}
				}
				continue
			}
			// --watch src/ cmd/: the words after it that are files or folders
			for i+1 < len(args) && watchPathArg(args[i+1], isName) {
				i++
				o.watchPaths = append(o.watchPaths, args[i])
			}
		case name == "no-save":
			if hasVal {
				if !truthy(val) && val != "false" {
					return o, nil, usagef("--no-save takes no value")
				}
				o.noSave = truthy(val)
			} else {
				o.noSave = true
			}
			o.set["no-save"] = true
		case loopValueFlags[name]:
			if !hasVal {
				if i+1 >= len(args) {
					return o, nil, usagef("flag --%s needs a value: %s", name, loopFlagKinds[name])
				}
				i++
				val = args[i]
			}
			o.set[name] = true
			switch name {
			case "exec":
				o.exec = val
			case "exec-a":
				o.execA = val
			case "exec-b":
				o.execB = val
			case "wait-for":
				o.waitFor = val
			case "exec-log":
				o.execLog = val
			case "exec-timeout":
				var d duration
				if err := d.Set(val); err != nil || d.d <= 0 {
					return o, nil, usagef("invalid value %q for --exec-timeout: want %s", val, loopFlagKinds[name])
				}
				o.execTimeout = d.d
			}
		default:
			rest = append(rest, arg)
		}
	}
	return o, rest, o.check(vs)
}

var loopFlagKinds = map[string]string{
	"exec":         `a command that starts your server, for example "go run ./cmd/api"`,
	"exec-a":       "the command that starts the first target's server",
	"exec-b":       "the command that starts the second target's server",
	"wait-for":     "host:port (ready when it accepts a connection) or a URL (ready when it answers 2xx or 3xx)",
	"exec-timeout": "a duration, for example 30s",
	"exec-log":     "a file for the server's output",
}

// watchPathArg reports whether the word after --watch is a path to watch.
func watchPathArg(s string, isName func(string) bool) bool {
	if strings.HasPrefix(s, "-") || strings.Contains(s, "://") || (isName != nil && isName(s)) {
		return false
	}
	_, err := os.Stat(s)
	return err == nil
}

func (o loopOptions) check(vs bool) error {
	switch {
	case !vs && (o.set["exec-a"] || o.set["exec-b"]):
		return usagef("--exec-a and --exec-b are for brench vs (one server per target); use --exec to start one server")
	case vs && o.set["exec"] && (o.set["exec-a"] || o.set["exec-b"]):
		return usagef("use --exec (one server for both targets) or --exec-a and --exec-b, not both")
	case vs && o.set["exec-a"] != o.set["exec-b"]:
		return usagef("--exec-a and --exec-b go together: one command per target")
	case vs && o.watch:
		return usagef("--watch reruns brench run; brench vs does not take it")
	case !o.hasExec() && o.set["wait-for"]:
		return usagef("--wait-for needs --exec: it waits for the server --exec starts")
	case !o.hasExec() && o.set["exec-timeout"]:
		return usagef("--exec-timeout needs --exec")
	case !o.hasExec() && o.set["exec-log"]:
		return usagef("--exec-log needs --exec")
	case strings.TrimSpace(o.exec+o.execA+o.execB) == "" && o.hasExec():
		return usagef("--exec needs a command, for example --exec \"go run ./cmd/api\"")
	}
	return nil
}

func (o loopOptions) hasExec() bool {
	return o.set["exec"] || o.set["exec-a"] || o.set["exec-b"]
}
