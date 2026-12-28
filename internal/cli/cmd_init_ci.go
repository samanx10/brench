package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"
)

// `brench init ci github|gitlab|circleci|jenkins` writes a CI file that
// starts the service, waits for it and runs brench with an SLO, keeping
// the reports. GitHub uses this repository's action; the others install
// the release with scripts/install.sh (checksum-verified), at the version
// in BRENCH_VERSION: "latest" until the user pins one. The ghcr.io image is
// distroless (no shell for a script step), so it is not used.

// ciInstallURL is the install script the CI files fetch.
const ciInstallURL = "https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh"

// ciInstall is the shell command that installs brench into
// $HOME/.local/bin (no root needed), at $BRENCH_VERSION.
const ciInstall = `curl -fsSL ` + ciInstallURL + ` | sh -s -- --version "$BRENCH_VERSION" --dir "$HOME/.local/bin"`

// ciBrench is the installed binary, called by its path: $HOME/.local/bin is
// not on every image's PATH.
const ciBrench = `$HOME/.local/bin/brench`

// ciPin is the comment next to BRENCH_VERSION.
const ciPin = "pin a release (v0.2.0) so every run uses the same brench"

var ciProviders = []struct{ name, file, about string }{
	{"github", ".github/workflows/brench.yml", "GitHub Actions, with the brench action (job summary, PR comment)"},
	{"gitlab", ".gitlab-ci.yml", "GitLab CI, JUnit report in the merge request"},
	{"circleci", ".circleci/config.yml", "CircleCI, test results and artifacts"},
	{"jenkins", "Jenkinsfile", "Jenkins declarative pipeline, JUnit and archived reports"},
}

const defaultCITarget = "http://127.0.0.1:8080/health"

type ciOpts struct {
	provider, config, url, slo, start, health, output string
	force, gate                                       bool
	private                                           bool
}

func (a *App) initCI(args []string) int {
	if len(args) == 0 || isHelpArg(args[0]) {
		a.showHelp(initHelp)
		if len(args) == 0 {
			fmt.Fprintln(a.stderr, "brench init ci: name a CI system:")
			for _, p := range ciProviders {
				fmt.Fprintf(a.stderr, "  %-9s %s\n", p.name, p.about)
			}
			return ExitUsage
		}
		return ExitOK
	}
	o := ciOpts{provider: strings.ToLower(args[0])}
	switch o.provider {
	case "gh", "github-actions", "actions":
		o.provider = "github"
	case "gl":
		o.provider = "gitlab"
	case "circle":
		o.provider = "circleci"
	}
	file := ""
	names := make([]string, len(ciProviders))
	for i, p := range ciProviders {
		names[i] = p.name
		if p.name == o.provider {
			file = p.file
		}
	}
	if file == "" {
		msg := fmt.Sprintf("brench init ci: unknown CI %q: want one of %s", args[0], strings.Join(names, ", "))
		if s := flagx.Suggest(o.provider, names); len(s) > 0 {
			msg += fmt.Sprintf(" (did you mean %s?)", s[0])
		} else {
			msg += "; other CI systems run the same commands: see docs/guide/ci.md"
		}
		fmt.Fprintln(a.stderr, msg)
		return ExitUsage
	}
	fs := flag.NewFlagSet("init ci", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.StringVar(&o.config, "config", "", "")
	fs.StringVar(&o.config, "f", "", "")
	fs.StringVar(&o.url, "url", "", "")
	fs.StringVar(&o.slo, "slo", "p99<500ms,error-rate<1%", "")
	fs.StringVar(&o.start, "start", "", "")
	fs.StringVar(&o.health, "health", "", "")
	fs.StringVar(&o.output, "output", file, "")
	fs.StringVar(&o.output, "o", file, "")
	fs.BoolVar(&o.force, "force", false, "")
	fs.BoolVar(&o.gate, "gate", false, "")
	rest := args[1:]
	var pos []string
	for len(rest) > 0 {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				a.showHelp(initHelp)
				return ExitOK
			}
			fmt.Fprintf(a.stderr, "brench init ci: %v\nRun 'brench help init' for usage.\n", flagx.Explain(err, fs))
			return ExitUsage
		}
		rest = fs.Args()
		if len(rest) > 0 {
			pos, rest = append(pos, rest[0]), rest[1:]
		}
	}
	switch {
	case len(pos) > 1:
		fmt.Fprintf(a.stderr, "brench init ci: want at most one URL, got %s\n", strings.Join(pos, " "))
		return ExitUsage
	case len(pos) == 1 && o.url != "":
		fmt.Fprintln(a.stderr, "brench init ci: give the URL once: as an argument or with --url")
		return ExitUsage
	case len(pos) == 1:
		o.url = pos[0]
	}
	o.url = localShorthand(o.url)
	if o.gate && o.provider != "github" {
		fmt.Fprintln(a.stderr, "brench init ci: --gate writes the GitHub interleaved gate (the action's gate mode); elsewhere use brench gate in the job, see docs/guide/ci.md#brench-gate")
		return ExitUsage
	}
	if o.config != "" && o.url != "" {
		fmt.Fprintln(a.stderr, "brench init ci: give a config file (-f) or a URL, not both")
		return ExitUsage
	}
	// The target: the config file (given, or brench.yaml here), else a URL.
	if o.config == "" && o.url == "" && !o.gate {
		for _, c := range []string{"brench.yaml", "brench.yml", "brench.json"} {
			if _, err := os.Stat(c); err == nil {
				o.config = c
				break
			}
		}
	}
	var cfgURLs models.TestConfig
	if o.config != "" {
		cfg, err := ciConfig(o.config, a.getenv)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench init ci: %v\n", err)
			return ExitUsage
		}
		cfgURLs = cfg
		o.config = filepath.ToSlash(o.config)
	} else if o.url == "" {
		o.url = defaultCITarget
	}
	if o.url != "" {
		if err := checkInitURL(initQuick, o.url); err != nil {
			fmt.Fprintf(a.stderr, "brench init ci: %v\n", err)
			return ExitUsage
		}
		cfgURLs = models.TestConfig{URL: o.url}
	}
	o.private = privateRunFlag(cfgURLs) != ""
	if o.health == "" {
		o.health = o.url
		if o.health == "" {
			// A scenario's first step may be a POST: poll the origin, any
			// answer means the service is up.
			o.health = firstURL(cfgURLs)
			if u, err := url.Parse(o.health); err == nil && cfgURLs.Scenario != nil && u.Host != "" {
				o.health = u.Scheme + "://" + u.Host + "/"
			}
		}
	}

	var text string
	switch o.provider {
	case "github":
		text = ciGitHub(o)
	case "gitlab":
		text = ciGitLab(o)
	case "circleci":
		text = ciCircle(o)
	case "jenkins":
		text = ciJenkins(o)
	}
	if o.output == "-" {
		fmt.Fprint(a.stdout, text)
		return ExitOK
	}
	if !o.force {
		if _, err := os.Stat(o.output); err == nil {
			fmt.Fprintf(a.stderr, "brench init ci: %s already exists; print the job with -o - and merge it in, or pass --force to replace the file\n", o.output)
			return ExitUsage
		}
	}
	if dir := filepath.Dir(o.output); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintf(a.stderr, "brench init ci: %v\n", err)
			return ExitRunFailed
		}
	}
	if err := writeFileAtomic(o.output, []byte(text)); err != nil {
		fmt.Fprintf(a.stderr, "brench init ci: %v\n", err)
		return ExitRunFailed
	}
	_ = os.Chmod(o.output, 0o644)
	fmt.Fprintf(a.stdout, "Wrote %s.\n", filepath.ToSlash(o.output))
	fmt.Fprintln(a.stdout, "\nBefore you commit it:")
	if o.start == "" {
		a.initSay(a.stdout, "  - replace ./start-my-service.sh with the command that starts your service in the job (marked TODO)", 4)
	}
	if o.config == "" && !o.gate {
		a.initSay(a.stdout, "  - point it at your endpoint, or keep a config: brench init writes brench.yaml, and brench init ci uses it when it is there", 4)
	}
	a.initSay(a.stdout, fmt.Sprintf("  - check the SLO (%s): shared CI machines are noisy, so leave headroom", o.slo), 4)
	if o.provider == "github" {
		a.initSay(a.stdout, "  - pin samanx10/brench@main to a release tag or commit SHA", 4)
	}
	fmt.Fprintln(a.stdout, "\nMore: docs/guide/ci.md (baselines, trends, brench gate).")
	return ExitOK
}

func firstURL(cfg models.TestConfig) string {
	if cfg.URL != "" {
		return cfg.URL
	}
	if cfg.Scenario != nil && len(cfg.Scenario.Steps) > 0 {
		return cfg.Scenario.Steps[0].URL
	}
	return ""
}

// runArgs is the brench command line (without "brench").
func (o ciOpts) runArgs(outDir string) string {
	target := "-f " + shellQuote(o.config)
	if o.config == "" {
		target = shellQuote(o.url) + " -c 10 -d 30s --warmup 5s"
	}
	cmd := "run " + target + " --slo " + shellQuote(o.slo)
	if o.private {
		cmd += " --allow-private"
	}
	if outDir != "" {
		p := outDir + "/brench"
		cmd += " --junit " + p + ".xml --json " + p + ".json --md " + p + ".md --html " + p + ".html"
	}
	return cmd
}

func (o ciOpts) startCmd() string {
	if o.start != "" {
		return o.start
	}
	return "./start-my-service.sh &"
}

func (o ciOpts) startComment() string {
	if o.start != "" {
		return ""
	}
	return "   # TODO: start your service in the background"
}

// waitCmd polls the target until it answers with any status (30 s), so the
// first requests do not hit a service that is still starting.
func (o ciOpts) waitCmd() string {
	if o.health == "" || strings.Contains(o.health, "{{") {
		return "sleep 5"
	}
	return "for i in $(seq 1 30); do curl -sS -o /dev/null " + shellQuote(o.health) + " && break; sleep 1; done"
}

func ciHeader(o ciOpts, comment string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s Made by `brench init ci %s`. Docs: docs/guide/ci.md\n", comment, o.provider)
	fmt.Fprintf(&b, "%s Starts the service, waits until it answers, runs a load test and fails the\n", comment)
	fmt.Fprintf(&b, "%s job when the SLO (%s) is missed: exit code 1 for a missed SLO,\n", comment, o.slo)
	fmt.Fprintf(&b, "%s 2 for a config mistake, 3 when the run itself failed.\n", comment)
	if o.private {
		fmt.Fprintf(&b, "%s --allow-private: the service runs inside the job, on loopback.\n", comment)
	}
	return b.String()
}

func ciGitHub(o ciOpts) string {
	if o.gate {
		return ciGitHubGate(o)
	}
	var b strings.Builder
	b.WriteString(ciHeader(o, "#"))
	b.WriteString(`name: load test
on:
  push:
    branches: [main]
  pull_request:
permissions:
  contents: read
  pull-requests: write          # for comment-on-pr
jobs:
  load:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - name: start the service
        run: |
          ` + o.startCmd() + o.startComment() + `
          ` + o.waitCmd() + `
      - uses: samanx10/brench@main   # pin a release tag or commit SHA in real use
        id: brench
        with:
`)
	if o.config != "" {
		b.WriteString("          config: " + yamlScalar(o.config) + "\n")
	} else {
		b.WriteString("          args: run " + o.url + " -c 10 -d 30s --warmup 5s\n")
	}
	b.WriteString("          slo: " + yamlScalar(o.slo) + "\n")
	if o.private {
		b.WriteString("          allow-private: \"true\"\n")
	}
	b.WriteString(`          comment-on-pr: "true"         # one PR comment with the summary, kept up to date
      - run: echo "p99 was ${{ steps.brench.outputs.p99_ms }} ms"
        if: always()
`)
	return b.String()
}

func ciGitHubGate(o ciOpts) string {
	target := o.url
	if target == "" || target == defaultCITarget {
		target = "http://127.0.0.1:8080/health"
	}
	pr := strings.Replace(target, ":8080", ":8081", 1)
	if pr == target {
		pr = target + " # TODO: the pull request build's URL"
	}
	return `# Made by ` + "`brench init ci github --gate`" + `. Docs: docs/guide/ci.md#the-action-in-gate-mode
# Builds the base commit and the pull request side by side and measures them
# in alternating rounds, so runner noise cancels; fails the job only when the
# pull request is significantly slower.
name: perf gate
on:
  pull_request:
permissions:
  contents: read
  pull-requests: write          # to post the PR comment
jobs:
  gate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with: { path: pr }
      - uses: actions/checkout@v7
        with: { ref: "${{ github.event.pull_request.base.sha }}", path: base }
      - name: start both builds   # TODO: start your service on :8080 (base) and :8081 (pull request)
        run: |
          (cd base && ./start-my-service.sh --port 8080) &
          (cd pr && ./start-my-service.sh --port 8081) &
          for i in $(seq 1 30); do curl -sS -o /dev/null ` + shellQuote(target) + ` && break; sleep 1; done
      - uses: samanx10/brench@main   # pin a release tag or commit SHA in real use
        with:
          baseline-target: ` + target + `
          command: ` + pr + ` -c 10 -d 10s --warmup 2s --allow-private
          rounds: "8"
`
}

func ciGitLab(o ciOpts) string {
	var b strings.Builder
	b.WriteString(ciHeader(o, "#"))
	b.WriteString(`# The brench image (ghcr.io/samanx10/brench) is distroless, with no shell, so
# a script: job cannot use it; this job installs the release instead
# (scripts/install.sh checks its SHA-256). Any image with sh, curl and tar
# works: use the one your service runs in.
load-test:
  stage: test
  image: buildpack-deps:bookworm-curl
  variables:
    BRENCH_VERSION: latest   # ` + ciPin + `
  script:
    - ` + ciInstall + `
    - ` + o.startCmd() + o.startComment() + `
    - ` + o.waitCmd() + `
    - mkdir -p results
    - ` + ciBrench + ` ` + o.runArgs("results") + `
  artifacts:
    when: always
    paths: [results/]
    reports:
      junit: results/brench.xml
`)
	return b.String()
}

func ciCircle(o ciOpts) string {
	var b strings.Builder
	b.WriteString(ciHeader(o, "#"))
	b.WriteString(`version: 2.1
jobs:
  load-test:
    docker:
      - image: cimg/base:current   # any image with sh, curl and tar
    environment:
      BRENCH_VERSION: latest   # ` + ciPin + `
    steps:
      - checkout
      - run:
          name: install brench
          command: ` + ciInstall + `
      - run:
          name: start the service
          command: ` + strings.TrimSuffix(o.startCmd(), " &") + o.startComment() + `
          background: true
      - run:
          name: wait until it answers
          command: ` + o.waitCmd() + `
      - run:
          name: load test
          command: mkdir -p results && ` + ciBrench + ` ` + o.runArgs("results") + `
      - store_test_results:
          path: results
      - store_artifacts:
          path: results
workflows:
  load:
    jobs:
      - load-test
`)
	return b.String()
}

func ciJenkins(o ciOpts) string {
	var b strings.Builder
	b.WriteString(ciHeader(o, "//"))
	b.WriteString(`// Needs sh, curl and tar on the agent: installs the brench release into
// $HOME/.local/bin (scripts/install.sh checks its SHA-256).
pipeline {
  agent any
  environment {
    BRENCH_VERSION = 'latest'   // ` + ciPin + `
  }
  stages {
    stage('install brench') {
      steps {
        sh '` + ciInstall + `'
      }
    }
    stage('load test') {
      steps {
        // One sh step: Jenkins stops the processes a step started when the
        // step ends, so a service started in an earlier step would be gone.
        // TODO: start your service in the background
        sh '''
          ` + o.startCmd() + `
          ` + o.waitCmd() + `
          mkdir -p results
          ` + ciBrench + ` ` + o.runArgs("results") + `
        '''
      }
    }
  }
  post {
    always {
      junit allowEmptyResults: true, testResults: 'results/brench.xml'
      archiveArtifacts artifacts: 'results/*', allowEmptyArchive: true
    }
  }
}
`)
	return b.String()
}

// yamlScalar quotes s for YAML when it needs quotes.
func yamlScalar(s string) string {
	if s == "" || strings.ContainsAny(s, ":#{}[],&*!|>'\"%@`") || strings.TrimSpace(s) != s {
		return yq(s)
	}
	return s
}

// ciConfig is the config a CI job will run, for its URLs: a plain config,
// or the first benchmark of a project file.
func ciConfig(path string, getenv func(string) string) (models.TestConfig, error) {
	p, err := readProject(path)
	if err != nil {
		return models.TestConfig{}, err
	}
	if p != nil {
		return p.rawConfig(p.names[0], getenv)
	}
	data, err := readConfigFile(path)
	if err != nil {
		return models.TestConfig{}, err
	}
	return lenientConfig(path, data, isJSONConfig(path, data), getenv)
}
