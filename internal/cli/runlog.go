package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/importer"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

// The run log is the default history (storepath.go): every brench run, curl,
// ws, grpc and run --agents adds its redacted result to it (the same
// redaction as --history), unless --no-save or BRENCH_NO_SAVE=1. Next to it,
// runs.commands.json keeps the command line of each run with its secrets
// replaced (redactArgs), for brench again.

// runMeta is what the run log keeps about a run besides its result.
type runMeta struct {
	// Args is the command line after "brench", secrets replaced by
	// redactedValue.
	Args []string `json:"args,omitempty"`
	// Dir is the working directory the run started in (relative paths in
	// Args are relative to it).
	Dir string `json:"dir,omitempty"`
	// Redacted names the flags whose values were not saved.
	Redacted []string `json:"redacted,omitempty"`
	// Stdin is true when the run read its input from stdin: it cannot be
	// repeated from the log.
	Stdin bool `json:"stdin,omitempty"`
	// Benchmark is the named benchmark (brench run NAME) the run used, and
	// Project its project file (absolute): two projects may both have an
	// "api".
	Benchmark string `json:"benchmark,omitempty"`
	Project   string `json:"project,omitempty"`
}

// truthy reports whether an environment switch is on (1, true, yes, on).
func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// runLogOff reports whether this process must not add to the run log.
func (a *App) runLogOff() bool {
	return a.noSave || truthy(a.getenv("BRENCH_NO_SAVE"))
}

// metaPath is the commands file next to a history file: runs.json ->
// runs.commands.json.
func metaPath(history string) string {
	ext := filepath.Ext(history)
	return strings.TrimSuffix(history, ext) + ".commands.json"
}

// forRunLog is the copy of a redacted result the run log keeps: without the
// raw latency samples (the histogram, percentiles and per-second windows
// stay), so a thousand runs stay a manageable file.
func forRunLog(safe models.FinalResult) models.FinalResult {
	safe.Samples = nil
	return safe
}

// saveRunLog adds safe (already redacted) to the default history. It never
// changes the exit code: a history that cannot be written is a note. skip is
// the --history file of the run, already written.
func (a *App) saveRunLog(safe models.FinalResult, skip string) {
	a.lastResult = &safe
	if a.runLogOff() || safe.Test.ID == "" {
		return
	}
	path := a.defaultStore().Path
	if path == "" {
		return
	}
	if skip != "" && samePath(skip, path) {
		a.saveMeta(path, safe.Test.ID, nil)
		return
	}
	st, err := store.NewFileStore(path, a.historyCap())
	if err == nil {
		err = st.Save(forRunLog(safe))
	}
	if err == nil {
		err = a.saveMeta(path, safe.Test.ID, st)
	}
	if err != nil {
		a.printWrapped(a.stderr, fmt.Sprintf("note: the run was not added to the run history (%s): %v. Turn this off with --no-save or BRENCH_NO_SAVE=1", path, err))
	}
}

// saveMeta writes this invocation's command line for run id next to the
// history at path; st (when known) tells which runs the history still holds.
func (a *App) saveMeta(path, id string, st *store.FileStore) error {
	keep := func(string) bool { return true }
	oldest := time.Time{}
	if st != nil {
		ids := map[string]bool{}
		oldest = time.Now()
		for _, r := range store.All(st) {
			ids[r.Test.ID] = true
			if r.Test.CreatedAt.Before(oldest) {
				oldest = r.Test.CreatedAt
			}
		}
		keep = func(id string) bool { return ids[id] }
	}
	return store.NewSidecar(metaPath(path)).Put(id, a.metaFor(), keep, oldest)
}

// metaFor describes this invocation for the run log.
func (a *App) metaFor() runMeta {
	m := runMeta{Benchmark: a.benchName, Project: a.benchFile}
	if len(a.invocation) == 0 {
		return m
	}
	m.Args, m.Redacted, m.Stdin = redactArgs(withoutWatch(a.invocation))
	if wd, err := os.Getwd(); err == nil {
		m.Dir = wd
	}
	return m
}

// runLogEntry is one run of a history with its command line (Meta is empty
// for runs saved without one: brench serve, mcp, older runs).
type runLogEntry struct {
	Run  models.FinalResult
	Meta runMeta
}

// loadRunLog reads a history file and its commands, newest first.
func loadRunLog(path string) ([]runLogEntry, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no runs saved yet (%s does not exist): brench run adds every run there unless --no-save or BRENCH_NO_SAVE=1 is set", path)
	} else if err != nil {
		return nil, err
	}
	st, err := store.NewFileStore(path, math.MaxInt32)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	runs := store.All(st)
	metas, _ := store.NewSidecar(metaPath(path)).Load() // a missing or broken commands file only loses the commands
	out := make([]runLogEntry, len(runs))
	for i, r := range runs {
		out[i].Run = r
		if e, ok := metas[r.Test.ID]; ok {
			_ = json.Unmarshal(e.Value, &out[i].Meta)
		}
	}
	return out, nil
}

// redactedValue replaces a secret in a saved command line.
const redactedValue = "[redacted]"

// Flags whose values are never saved: credentials, bodies and tokens.
var (
	secretFlags = map[string]bool{"bearer": true, "basic-auth": true, "u": true, "user": true,
		"metrics-header": true, "agent-token": true}
	bodyFlags = map[string]bool{"body": true, "b": true}
	urlFlags  = map[string]bool{"url": true, "proxy": true, "x": true, "share": true, "otlp": true, "influx": true}
	// curl flags whose values may hold a secret or a body.
	curlSecretFlags = map[string]bool{"H": true, "header": true, "u": true, "user": true, "U": true, "proxy-user": true,
		"d": true, "data": true, "data-raw": true, "data-binary": true, "data-ascii": true, "data-urlencode": true, "json": true,
		"F": true, "form": true, "form-string": true, "b": true, "cookie": true, "oauth2-bearer": true, "variable": true}
)

// redactArgs returns args with every secret replaced by redactedValue: the
// values of --bearer, --basic-auth, --metrics-header and --agent-token, a
// sensitive -H header (Authorization, Cookie, API keys: the --history rule),
// an inline -b body (-b @file is kept), ws --message and grpc --data,
// credentials and secret-looking query values in URLs, and in a brench curl
// command line every sensitive header and every data, form, cookie and user
// value. redacted names what was replaced; stdin reports a run that read its
// input from stdin.
func redactArgs(args []string) (out, redacted []string, stdin bool) {
	r := &argRedactor{out: append([]string(nil), args...)}
	if len(r.out) == 0 {
		return r.out, nil, false
	}
	switch cmd := r.out[0]; cmd {
	case "curl":
		// brench's run flags, then the curl command (after -- or the word curl)
		// without -- or the word curl, every argument is curl's
		cut := 1
		for i := 1; i < len(r.out); i++ {
			if r.out[i] == "--" || importer.IsCurlWord(r.out[i]) {
				cut = i
				break
			}
		}
		r.scan("run", 1, cut)
		from := cut
		if from < len(r.out) && r.out[from] == "--" {
			from++
		}
		r.scan("curl", from, len(r.out))
	case "run", "ws", "websocket", "grpc":
		r.scan(strings.Replace(cmd, "websocket", "ws", 1), 1, len(r.out))
	default:
		r.scan("run", 0, len(r.out)) // brench URL [flags], brench NAME [flags]
	}
	return r.out, r.redacted, r.stdin
}

type argRedactor struct {
	out      []string
	redacted []string
	stdin    bool
	urlSeen  bool // the run's URL positional has passed (request items follow)
}

func (r *argRedactor) note(name string) {
	for _, x := range r.redacted {
		if x == name {
			return
		}
	}
	r.redacted = append(r.redacted, name)
}

func (r *argRedactor) positional(mode string, i int) {
	v := r.out[i]
	switch {
	case mode == "curl" && strings.ContainsAny(v, " \t\n"):
		// a whole curl command line in one argument
		r.out[i] = redactedValue
		r.note("curl command")
	case mode == "curl" && v == "-":
		r.stdin = true
	case strings.Contains(v, "://"):
		r.urlSeen = true
		if red := loadtest.RedactURL(v); red != v {
			r.out[i] = red
			r.note("URL")
		}
	case mode == "run" && !r.urlSeen && !runMethods[strings.ToUpper(v)]:
		// the URL of brench [METHOD] URL ITEMS, perhaps the :8080/path
		// shorthand, which has no scheme
		r.urlSeen = true
		if red := loadtest.RedactTarget(v); red != v {
			r.out[i] = red
			r.note("URL")
		}
	case mode == "run":
		r.requestItem(i)
	}
}

// requestItem redacts a request item (Header:value, field=value,
// param==value; requestitems.go) whose value is a secret: a sensitive
// header, or a field or query parameter whose name looks like one
// (the same rule as URL query redaction). Files (field=@file) are kept.
func (r *argRedactor) requestItem(i int) {
	it, ok := parseReqItem(r.out[i])
	if !ok || it.value == "" || it.value == redactedValue {
		return
	}
	sep := map[string]string{"header": ":", "query": "==", "field": "=", "json": ":="}[it.kind]
	switch it.kind {
	case "header":
		if !sensitiveHeader(it.key) {
			return
		}
	case "query", "field", "json":
		if !secretName(it.key) && (it.kind != "json" || !jsonHasSecret(it.value)) {
			return
		}
	default:
		return
	}
	// keep the key as typed (escapes included): everything before the separator
	raw := r.out[i]
	r.out[i] = raw[:len(raw)-len(it.value)-len(sep)] + sep + redactedValue
	r.note(requestItemNote + it.key)
}

// secretName: a field or query parameter name that holds a secret, by the
// URL query rule.
func secretName(key string) bool {
	probe := "http://x/?" + url.QueryEscape(key) + "=v"
	return loadtest.RedactURL(probe) != probe
}

// jsonHasSecret reports whether a field:=JSON value holds an object with a
// secret-looking key at any depth (creds:='{"password":"x"}').
func jsonHasSecret(raw string) bool {
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return false
	}
	var walk func(any) bool
	walk = func(v any) bool {
		switch t := v.(type) {
		case map[string]any:
			for k, x := range t {
				if secretName(k) || walk(x) {
					return true
				}
			}
		case []any:
			for _, x := range t {
				if walk(x) {
					return true
				}
			}
		}
		return false
	}
	return walk(v)
}

// requestItemNote starts the run-log note for a redacted request item.
const requestItemNote = "request item "

// scan redacts out[from:to] read as the flags of mode: run, ws, grpc or curl.
func (r *argRedactor) scan(mode string, from, to int) {
	for i := from; i < to; i++ {
		arg := r.out[i]
		if arg == "--" {
			for j := i + 1; j < to; j++ {
				r.positional(mode, j)
			}
			return
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			r.positional(mode, i)
			continue
		}
		dashes := "-"
		if strings.HasPrefix(arg, "--") {
			dashes = "--"
		}
		name, val, hasVal := strings.Cut(arg[len(dashes):], "=")
		// curl reads a short option's value attached to it, also after
		// bundled switches: -HAuthorization:x, -uuser:pw, -sSdpw=1.
		prefix := ""
		if mode == "curl" && dashes == "-" && len(arg) > 2 {
			if j := curlShortValueAt(arg); j > 0 {
				name, val, hasVal = string(arg[j]), arg[j+1:], j+1 < len(arg)
				prefix = arg[:j+1]
			}
		}
		vi := -1
		if !hasVal {
			if takesNoValue(mode, name) || i+1 >= to {
				continue
			}
			vi = i + 1
			val = r.out[vi]
		}
		set := func(v string) {
			switch {
			case vi >= 0:
				r.out[vi] = v
			case prefix != "":
				r.out[i] = prefix + v
			default:
				r.out[i] = dashes + name + "=" + v
			}
		}
		header := name == "H" || name == "header"
		redactHeader := func() {
			if headerArgSensitive(val) {
				n, _, _ := strings.Cut(val, ":")
				set(strings.TrimSpace(n) + ": " + redactedValue)
				r.note("-H " + strings.TrimSpace(n))
			}
		}
		switch {
		case mode != "curl" && (name == "f" || name == "config") && val == "-":
			r.stdin = true
		case header:
			redactHeader()
		case mode == "curl" && curlSecretFlags[name]:
			if !strings.HasPrefix(val, "@") || name == "b" || name == "cookie" || name == "u" || name == "user" {
				set(redactedValue)
				r.note(flagWord(name))
			}
		case mode == "curl":
			if name == "url" {
				if red := loadtest.RedactURL(val); red != val {
					set(red)
					r.note("URL")
				}
			}
		case secretFlags[name]:
			set(redactedValue)
			r.note(flagWord(name))
		case bodyFlags[name]:
			if !strings.HasPrefix(val, "@") && val != "" {
				set(redactedValue)
				r.note(flagWord(name))
			}
		case (name == "message" && mode == "ws") || (name == "data" && mode == "grpc"):
			set(redactedValue)
			r.note("--" + name)
		case urlFlags[name]:
			if red := loadtest.RedactURL(val); red != val {
				set(red)
				r.note(flagWord(name))
			}
		}
		if vi >= 0 {
			i = vi
		}
	}
}

// curlShortValueAt is the index in a short curl option group (-sSuuser:pw)
// of the first letter that takes a value, which is the rest of the group or
// the next argument; 0 when no letter takes one.
func curlShortValueAt(arg string) int {
	for j := 1; j < len(arg); j++ {
		if curlValueFlags[string(arg[j])] {
			return j
		}
	}
	return 0
}

// flagWord is a flag as typed: -u, --bearer.
func flagWord(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

// headerArgSensitive reports whether a "Name: value" header argument is one
// history never keeps.
func headerArgSensitive(h string) bool {
	n, _, ok := strings.Cut(h, ":")
	return ok && sensitiveHeader(strings.TrimSpace(n))
}

// takesNoValue reports whether a flag of mode (run, ws, grpc, curl) is
// given without a value.
func takesNoValue(mode, name string) bool {
	if mode == "curl" {
		return !curlValueFlags[name]
	}
	if runBoolFlags[name] || loopBoolFlags[name] || name == "agent-insecure" {
		return true
	}
	for _, set := range [][]protoFlag{wsFlags, grpcFlags} {
		for _, f := range set {
			if f.name == name {
				return !f.value
			}
		}
	}
	return false
}

// curlValueFlags are the curl flags that take a value.
var curlValueFlags = map[string]bool{"H": true, "header": true, "u": true, "user": true, "U": true, "proxy-user": true,
	"d": true, "data": true, "data-raw": true, "data-binary": true, "data-ascii": true, "data-urlencode": true, "json": true,
	"F": true, "form": true, "form-string": true, "b": true, "cookie": true, "oauth2-bearer": true, "variable": true,
	"X": true, "request": true, "A": true, "user-agent": true, "e": true, "referer": true, "url": true, "K": true, "config": true,
	"m": true, "max-time": true, "connect-timeout": true, "x": true, "proxy": true, "cacert": true, "cert": true, "E": true, "key": true,
	"resolve": true, "connect-to": true, "T": true, "upload-file": true, "o": true, "output": true}

// withoutWatch drops --watch and its paths: brench again repeats one run of
// a watch, it does not start watching.
func withoutWatch(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		x := args[i]
		if x == "--" {
			return append(out, args[i:]...)
		}
		name, _, hasVal := strings.Cut(strings.TrimLeft(x, "-"), "=")
		if strings.HasPrefix(x, "-") && name == "watch" {
			for !hasVal && i+1 < len(args) && watchPathArg(args[i+1], isBenchmarkName) {
				i++
			}
			continue
		}
		out = append(out, x)
	}
	return out
}
