package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"gopkg.in/yaml.v3"
)

const validateHelp = `Usage:
  brench validate [FILE...] [flags]

Checks config files without sending any load: the YAML or JSON, every
field name (with "did you mean"), the values and limits, templates, data
and TLS files, and each environment. With no FILE it checks brench.yaml (or
brench.yml, brench.json) in this folder; - reads stdin. Exit 0 when every
file is valid, 2 otherwise.

Flags:
  -e, --env NAME          check only environment NAME (default: the top level
                          and every environment)
      --env-file FILE     values for ${env:NAME}, NAME=value lines (your
                          environment wins)
      --allow-missing-env a ${env:NAME} that is not set is a warning, not an
                          error (CI that checks configs without the secrets)
  -o, --output F          text (default) or json: {"ok", "files": [{"file",
                          "environment", "ok", "errors": [{"line", "message"}],
                          "warnings"}]}

Examples:
  brench validate                         brench.yaml in this folder
  brench validate bench/*.yaml -o json    every file, for an editor or CI
  brench validate -e staging --env-file staging.env
  brench run --dry-run                    see the resolved plan of a config
`

// validateResult is one file (and environment) checked.
type validateResult struct {
	File        string          `json:"file"`
	Environment string          `json:"environment,omitempty"`
	Benchmark   string          `json:"benchmark,omitempty"`
	OK          bool            `json:"ok"`
	Errors      []validateError `json:"errors,omitempty"`
	Warnings    []string        `json:"warnings,omitempty"`
}

type validateError struct {
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

type validateOpts struct {
	env, envFile, output string
	allowMissing         bool
	files                []string
}

func (a *App) validate(args []string) int {
	var o validateOpts
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	for _, n := range []string{"env", "e"} {
		fs.StringVar(&o.env, n, "", "")
	}
	fs.StringVar(&o.envFile, "env-file", "", "")
	for _, n := range []string{"output", "o"} {
		fs.StringVar(&o.output, n, "text", "")
	}
	fs.BoolVar(&o.allowMissing, "allow-missing-env", false, "")
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				a.showHelp(validateHelp)
				return ExitOK
			}
			fmt.Fprintf(a.stderr, "brench validate: %v\nRun 'brench help validate' for usage.\n", flagx.Explain(err, fs))
			return ExitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		o.files = append(o.files, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if o.output != "text" && o.output != "json" {
		fmt.Fprintf(a.stderr, "brench validate: -o %q: use text or json\n", o.output)
		return ExitUsage
	}
	if len(o.files) == 0 {
		p, _ := findConfig(".")
		if p == "" {
			fmt.Fprintln(a.stderr, "brench validate: no brench.yaml, brench.yml or brench.json in this folder: name a file (brench validate bench.yaml) or make one with brench init")
			return ExitUsage
		}
		o.files = []string{p}
	}
	var envFile map[string]string
	if o.envFile != "" {
		m, err := readEnvFile(o.envFile)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench validate: %v\n", err)
			return ExitUsage
		}
		envFile = m
	}
	var stdin []byte
	var results []validateResult
	for _, f := range o.files {
		var data []byte
		var err error
		if f == "-" {
			if stdin == nil {
				stdin, err = io.ReadAll(io.LimitReader(a.stdin, maxConfigBytes+1))
			}
			data = stdin
		} else {
			data, err = readConfigFile(f)
		}
		if err != nil {
			results = append(results, validateResult{File: f, Errors: splitErrors(err, f)})
			continue
		}
		results = append(results, a.validateData(f, data, o, envFile)...)
	}
	ok := true
	for _, r := range results {
		ok = ok && r.OK
	}
	if o.output == "json" {
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		_ = enc.Encode(struct {
			OK    bool             `json:"ok"`
			Files []validateResult `json:"files"`
		}{ok, results})
	} else {
		for _, r := range results {
			name := r.File
			switch {
			case r.Benchmark != "" && r.Environment != "":
				name += " (benchmark " + r.Benchmark + ", -e " + r.Environment + ")"
			case r.Benchmark != "":
				name += " (benchmark " + r.Benchmark + ")"
			case r.Environment != "":
				name += " (-e " + r.Environment + ")"
			}
			if r.OK {
				fmt.Fprintf(a.stdout, "ok    %s\n", name)
			}
			for _, e := range r.Errors {
				at := name
				if e.Line > 0 {
					at += ":" + strconv.Itoa(e.Line)
				}
				fmt.Fprintf(a.stdout, "error %s: %s\n", at, e.Message)
			}
			for _, w := range r.Warnings {
				fmt.Fprintf(a.stdout, "warn  %s: %s\n", name, w)
			}
		}
	}
	if !ok {
		return ExitUsage
	}
	return ExitOK
}

// validateData checks one config: the top level and each environment (or
// only -e).
func (a *App) validateData(name string, data []byte, o validateOpts, envFile map[string]string) []validateResult {
	isJSON := isJSONConfig(name, data)
	if name == "-" {
		name, isJSON = stdinName, isJSONConfig("", data)
	}
	doc, err := decodeDoc(name, data, isJSON)
	if err != nil {
		return []validateResult{{File: name, Errors: splitErrors(err, name)}}
	}
	// What to check: the file (each environment), or each benchmark of a
	// project file (each environment it has, its own and the file's).
	type unit struct{ bench, env string }
	var units []unit
	envsOf := func(names ...[]string) []string {
		if o.env != "" {
			return []string{o.env}
		}
		out := []string{""}
		seen := map[string]bool{}
		for _, l := range names {
			for _, n := range l {
				if !seen[n] {
					seen[n] = true
					out = append(out, n)
				}
			}
		}
		return out
	}
	var proj *project
	if len(doc.Benchmarks) > 0 {
		p, err := readProjectData(name, data)
		if err != nil {
			return []validateResult{{File: name, Errors: splitErrors(err, name)}}
		}
		proj = p
		for _, b := range p.names {
			own := make([]string, 0, len(doc.Benchmarks[b].Environments))
			for n := range doc.Benchmarks[b].Environments {
				own = append(own, n)
			}
			sort.Strings(own)
			for _, env := range envsOf(doc.envNames(), own) {
				units = append(units, unit{b, env})
			}
		}
	} else {
		for _, env := range envsOf(doc.envNames()) {
			units = append(units, unit{"", env})
		}
	}
	// Placeholders without a default that nothing sets; each unit reports
	// the ones it uses (another environment's secret is not this one's).
	candidates := missingEnv(data, a.getenv, envFile)
	var out []validateResult
	for _, u := range units {
		env := u.env
		r := validateResult{File: name, Environment: env, Benchmark: u.bench}
		used := map[string]bool{}
		getenv := func(n string) string {
			if v := a.getenv(n); v != "" {
				return v
			}
			if slices.Contains(candidates, n) {
				used[n] = true
				return "brench-validate"
			}
			return ""
		}
		ro := runOptions{configPath: name, envName: env, allowPrivate: true, set: map[string]bool{}, info: &configInfo{}}
		lo := loadOptions{env: env, file: envFile, getenv: getenv, info: ro.info}
		var cfg models.TestConfig
		var err error
		if proj != nil {
			cfg, err = proj.config(u.bench, lo)
		} else {
			cfg, err = loadConfigData(name, data, isJSON, dirOf(name), lo)
		}
		if err == nil {
			ro.configPath = "" // loaded above; testConfig applies defaults and checks
			ro.base = &cfg
			full, limits, _, terr := ro.testConfig(a.getenv)
			err = terr
			if err == nil {
				limits.AllowPrivate = true // nothing is sent: a local target is fine here
				err = ro.info.fileWords(loadtest.ValidateConfig(full, limits))
			}
			if err == nil {
				_, err = ro.engineSetup(full) // data and TLS files
			}
		}
		missing := make([]string, 0, len(used))
		for n := range used {
			missing = append(missing, n)
		}
		sort.Strings(missing)
		switch {
		case len(missing) > 0 && !o.allowMissing:
			// (other errors may come from the stand-in value: this one first)
			where := "your environment"
			if envFile != nil {
				where += " or --env-file"
			}
			them := "them"
			if len(missing) == 1 {
				them = "it"
			}
			r.Errors = []validateError{{Message: fmt.Sprintf("not set in %s: %s (set %s, use --env-file, give a default as ${env:NAME:-value}, or pass --allow-missing-env)", where, strings.Join(missing, ", "), them)}}
			out = append(out, r)
			continue
		case len(missing) > 0:
			r.Warnings = append(r.Warnings, "not set, checked with a stand-in value: "+strings.Join(missing, ", "))
		}
		if err != nil {
			r.Errors = append(r.Errors, splitErrors(err, name)...)
		}
		r.OK = len(r.Errors) == 0
		out = append(out, r)
	}
	return out
}

func dirOf(name string) string {
	if name == stdinName {
		return "."
	}
	i := strings.LastIndexAny(name, `/\`)
	if i < 0 {
		return "."
	}
	return name[:i]
}

// missingEnv lists the ${env:NAME} placeholders without a default whose
// variable is set neither in the environment nor in the env file.
func missingEnv(data []byte, getenv func(string) string, file map[string]string) []string {
	var out []string
	for _, m := range placeholderRE.FindAllStringSubmatch(configValues(data), -1) {
		if m[2] != "" { // a default or a message: not missing
			continue
		}
		n := m[1]
		if getenv(n) != "" || file[n] != "" {
			continue
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return dedupe(out)
}

// configValues is the text of every value (and key) of a YAML or JSON
// config, without its comments: brench init writes commented examples such
// as "#   Authorization: ${env:TOKEN}", which a run never reads. A file that
// does not parse is returned whole (the parse error is reported anyway).
func configValues(data []byte) string {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil {
		return string(data)
	}
	var b strings.Builder
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Kind == yaml.ScalarNode {
			b.WriteString(n.Value)
			b.WriteByte('\n')
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(&doc)
	return b.String()
}

var placeholderRE = regexp.MustCompile(`(?:^|[^$])\$\{env:([A-Za-z_][A-Za-z0-9_]*)(:[-?])?`)

func dedupe(s []string) []string {
	out := s[:0]
	for i, x := range s {
		if i == 0 || s[i-1] != x {
			out = append(out, x)
		}
	}
	return out
}

var lineRE = regexp.MustCompile(`^line (\d+): `)

// splitErrors turns a load error into line-numbered errors: the "config
// file NAME: " prefix goes, and YAML's several errors become one each.
func splitErrors(err error, name string) []validateError {
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "config file "+name+": ")
	var parts []string
	if lineRE.MatchString(msg) {
		parts = strings.Split(msg, "; line ")
		for i := 1; i < len(parts); i++ {
			parts[i] = "line " + parts[i]
		}
	} else {
		parts = []string{msg}
	}
	out := make([]validateError, 0, len(parts))
	for _, p := range parts {
		e := validateError{Message: p}
		if m := lineRE.FindStringSubmatch(p); m != nil {
			e.Line, _ = strconv.Atoi(m[1])
			e.Message = p[len(m[0]):]
		}
		out = append(out, e)
	}
	return out
}
