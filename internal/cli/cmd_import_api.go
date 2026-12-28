package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/importer"
	"github.com/samanx10/brench/internal/models"
)

// importAPI is `brench import http|postman|bruno`: request collections that
// developers keep next to their code.
func (a *App) importAPI(kind string, args []string) int {
	fs := flag.NewFlagSet("import "+kind, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var (
		out, name, env, envFile, privFile, environment, folder string
		showSecrets, weighted                                  bool
		maxSteps                                               int
	)
	fs.StringVar(&out, "output", "", "")
	fs.StringVar(&out, "o", "", "")
	fs.StringVar(&name, "name", "", "")
	fs.IntVar(&maxSteps, "max-steps", importer.MaxSteps, "")
	fs.BoolVar(&showSecrets, "show-secrets", false, "")
	fs.BoolVar(&weighted, "weighted", false, "")
	switch kind {
	case "http":
		fs.StringVar(&env, "env", "", "")
		fs.StringVar(&envFile, "env-file", "", "")
		fs.StringVar(&privFile, "private-env-file", "", "")
	case "postman":
		fs.StringVar(&environment, "environment", "", "")
		fs.StringVar(&environment, "e", "", "")
		fs.StringVar(&folder, "folder", "", "")
	case "bruno":
		fs.StringVar(&env, "env", "", "")
		fs.StringVar(&folder, "folder", "", "")
	}
	var positional []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				a.showHelp(importHelp)
				return ExitOK
			}
			fmt.Fprintf(a.stderr, "brench import %s: %v\nRun 'brench help import' for usage.\n", kind, flagx.Explain(err, fs))
			return ExitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	what := "one file"
	if kind == "bruno" {
		what = "one collection folder"
	}
	if len(positional) != 1 {
		fmt.Fprintf(a.stderr, "brench import %s: want %s, got %d arguments\nRun 'brench help import' for usage.\n", kind, what, len(positional))
		return ExitUsage
	}
	if maxSteps < 1 || maxSteps > importer.MaxSteps {
		fmt.Fprintf(a.stderr, "brench import %s: --max-steps must be between 1 and %d (a scenario holds at most %d steps)\n", kind, importer.MaxSteps, importer.MaxSteps)
		return ExitUsage
	}
	file := positional[0]
	if isURLArg(file) {
		fmt.Fprintf(a.stderr, "brench import %s: %s is a URL: export the %s to a file and pass the file\n", kind, file, map[string]string{"http": ".http file", "postman": "collection (v2.1)", "bruno": "collection"}[kind])
		return ExitUsage
	}
	ao := importer.APIOptions{Weighted: weighted, MaxSteps: maxSteps, ShowSecrets: showSecrets}
	var (
		res importer.APIResult
		err error
	)
	switch kind {
	case "http":
		var data []byte
		if data, err = readInputFile(file); err != nil {
			fmt.Fprintf(a.stderr, "brench import http: %v\n", err)
			return ExitUsage
		}
		res, err = importer.ImportHTTPFile(data, importer.HTTPFileOptions{APIOptions: ao, Path: file, Env: env, EnvFile: envFile, PrivateEnvFile: privFile})
	case "postman":
		var data, envData []byte
		if data, err = readInputFile(file); err != nil {
			fmt.Fprintf(a.stderr, "brench import postman: %v\n", err)
			return ExitUsage
		}
		if environment != "" {
			if envData, err = readInputFile(environment); err != nil {
				fmt.Fprintf(a.stderr, "brench import postman: environment: %v\n", err)
				return ExitUsage
			}
		}
		res, err = importer.ImportPostman(data, importer.PostmanOptions{APIOptions: ao, Environment: envData, Folder: folder, Dir: filepath.Dir(file)})
	case "bruno":
		res, err = importer.ImportBruno(file, importer.BrunoOptions{APIOptions: ao, Env: env, Folder: folder})
	}
	for _, n := range res.Notes {
		fmt.Fprintf(a.stderr, "note: %s\n", n)
	}
	for _, u := range res.Unsupported {
		fmt.Fprintf(a.stderr, "not imported: %s\n", u)
	}
	for _, s := range res.Skipped {
		fmt.Fprintf(a.stderr, "skipped %s: %s\n", s.What, s.Why)
	}
	base := filepath.Base(filepath.Clean(file))
	if err != nil {
		fmt.Fprintf(a.stderr, "brench import %s: %s: %v\n", kind, base, err)
		return ExitUsage
	}
	cfg := res.Config
	switch {
	case name != "":
		cfg.Name = name
	case cfg.Name == "":
		cfg.Name = strings.TrimSuffix(base, filepath.Ext(base))
		cfg.Name = strings.TrimSuffix(cfg.Name, ".postman_collection")
	}
	cfg.Workers = defaultConcurrency
	cfg.DurationSeconds = 30
	var header string
	if cfg.Scenario == nil {
		header = fmt.Sprintf("Imported by brench import %s from %s: 1 request.", kind, base)
	} else {
		header = fmt.Sprintf("Imported by brench import %s from %s: %d %s, %s mode.", kind, base,
			len(cfg.Scenario.Steps), plural(len(cfg.Scenario.Steps), "step", "steps"), cfg.Scenario.Mode)
	}
	if len(res.Skipped) > 0 {
		header += fmt.Sprintf("\n%d skipped (listed on stderr when imported).", len(res.Skipped))
	}
	if len(res.Unsupported) > 0 {
		header += fmt.Sprintf("\n%d %s not imported (scripts and the like; listed on stderr when imported).", len(res.Unsupported), plural(len(res.Unsupported), "part", "parts"))
	}
	if len(res.Chained) > 0 {
		header += fmt.Sprintf("\n\nChained from responses (%d):", len(res.Chained))
		for _, c := range res.Chained {
			fmt.Fprintf(a.stderr, "chained %s\n", c)
			header += "\n  " + c.String()
		}
		header += "\n"
	}
	note := ""
	if len(res.Env) > 0 {
		note = "secrets and variables without a value became ${env:NAME} placeholders; set " + strings.Join(res.Env, ", ") + " before running the config"
		if kind != "http" || !showSecrets {
			note += " (--show-secrets keeps secrets written in the file itself"
			if kind == "http" {
				note += "; private environment values are never written out"
			}
			note += ")"
		}
	}
	return a.writeImportedRun(cfg, header, out, res.Env, note, privateRunFlag(cfg))
}

// privateRunFlag is " --allow-private" when a target of cfg is loopback or a
// private address written as such (no DNS lookup), else "".
func privateRunFlag(cfg models.TestConfig) string {
	urls := []string{cfg.URL}
	if cfg.Scenario != nil {
		for _, st := range cfg.Scenario.Steps {
			urls = append(urls, st.URL)
		}
	}
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		h := strings.ToLower(u.Hostname())
		if h == "localhost" || strings.HasSuffix(h, ".localhost") {
			return " --allow-private"
		}
		if ip := net.ParseIP(h); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
			return " --allow-private"
		}
	}
	return ""
}
