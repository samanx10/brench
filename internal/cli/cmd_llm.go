package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/llm"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
	"github.com/samanx10/brench/internal/tui"
)

const llmHelp = `Usage: brench llm --base-url URL --model NAME [flags]

Benchmarks an OpenAI-compatible streaming chat endpoint (POST
{base}/chat/completions, stream=true): vLLM, Ollama, llama.cpp server, LM
Studio, OpenRouter, Groq, OpenAI.

Measures per concurrency level:
  TTFT        request sent to the first content token (role-only chunks do not
              count)
  ITL         gap between consecutive content tokens
  E2E         request sent to the end of the stream
  tok/s       all output tokens / level wall time, and per stream
              tokens / (E2E - TTFT)

Basics (the request):
      --base-url URL       API base, e.g. http://127.0.0.1:11434/v1 (required)
      --model NAME         model name sent in the request (required)
      --api-key-env NAME   read the API key from this environment variable
                           (never stored or printed)
      --prompt TEXT        prompt to send (default: the medium built-in prompt)
      --prompt-file FILE   read the prompt from a file
      --prompt-set NAME    built-in prompt: short, medium or long
      --max-tokens N       max_tokens per request (default 256)
      --temperature F      sampling temperature (default 0)
      --timeout D          per-request timeout including the stream (default
                           120s)
      --no-usage           do not ask for stream_options.include_usage (for
                           servers that reject it)

Load shape:
  -c, --concurrency LIST   concurrency sweep, e.g. 1,4,16 (default 1)
  -d, --duration D         time per level, e.g. 30s (default 30s)
  -n, --requests N         requests per level instead of a duration

Goodput (per-request SLO):
      --slo LIST           a request is good when it finished and met every
                           check: ttft (first token), itl (its mean gap between
                           tokens, alias tpot), e2e (whole stream); e.g.
                           'ttft<500ms,itl<50ms'. Each level shows good req/s,
                           and the verdict names the highest concurrency meeting
                           the SLO
      --slo-attainment P   share of good requests a level needs (default 99%)

Output:
  -o, --output F           print one format to stdout: json, md, html, csv (one
                           row per level) or text; or write FILE.json, .md,
                           .html or .csv
      --json FILE          write the LLMRun JSON (- for stdout)
      --md FILE            write a Markdown summary (- for stdout)
      --html FILE          write the self-contained HTML report (- for stdout)
      --csv FILE           write one row per concurrency level as CSV (- for
                           stdout)
      --share-dir DIR      write report.html, poster.svg/.png, og.svg/.png,
                           badge.svg/.png, summary.md and result.json into DIR
                           (see brench help report)
      --share URL          upload the redacted result to a brench share server
                           and print the link (see brench help share)
      --name NAME          a label stored with the result
      --no-color           no ANSI escapes in the terminal (also: NO_COLOR=1)
      --live / --no-live   live per-level dashboard on stderr (default on a
                           terminal)

Safety:
      --allow-private      allow localhost and private addresses (your own
                           Ollama, vLLM, ...)
      --allow-loopback     allow this machine only (127.0.0.1, ::1, localhost)

Unlike ws and grpc, llm has its own flags only: run flags such as --rate do
not apply, and --slo here judges each request (above), not the whole run.

Examples:
  brench llm --base-url http://127.0.0.1:11434/v1 --model llama3.2 \
    --allow-private -c 1,2,4 -n 20
  brench llm --base-url https://api.openai.com/v1 --model gpt-4o-mini \
    --api-key-env OPENAI_API_KEY -c 1,4 -d 20s
  brench llm --base-url http://127.0.0.1:8000/v1 --model qwen --allow-private \
    -c 1,4,8,16 -n 50 --slo 'ttft<500ms,itl<50ms'
`

func parseConcurrency(s string) ([]int, error) {
	var out []int
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("invalid -c value %q: want positive whole numbers separated by commas, for example -c 1,4,16", p)
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, errors.New("-c is empty: give the concurrency levels to sweep, for example -c 1,4,16")
	}
	return out, nil
}

func (a *App) llm(args []string) int {
	fs := flag.NewFlagSet("llm", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		cfg                                        models.LLMConfig
		conc, promptFile, keyEnv, jsonOut, mdOut   string
		htmlOut, csvOut                            string
		sloSpec, attain                            string
		shareDir, shareURL                         string
		dur, timeout                               time.Duration
		allowPrivate, allowLoopback, noUsage, help bool
		noColor                                    bool
		live, noLive                               bool
	)
	fs.StringVar(&cfg.BaseURL, "base-url", "", "")
	fs.StringVar(&cfg.Model, "model", "", "")
	fs.StringVar(&conc, "concurrency", "1", "")
	fs.StringVar(&conc, "c", "1", "")
	fs.DurationVar(&dur, "duration", 30*time.Second, "")
	fs.DurationVar(&dur, "d", 30*time.Second, "")
	fs.IntVar(&cfg.RequestsPerLevel, "requests", 0, "")
	fs.IntVar(&cfg.RequestsPerLevel, "n", 0, "")
	fs.IntVar(&cfg.MaxTokens, "max-tokens", 256, "")
	fs.StringVar(&cfg.Prompt, "prompt", "", "")
	fs.StringVar(&promptFile, "prompt-file", "", "")
	fs.StringVar(&cfg.PromptSet, "prompt-set", "", "")
	fs.Float64Var(&cfg.Temperature, "temperature", 0, "")
	fs.DurationVar(&timeout, "timeout", 120*time.Second, "")
	fs.StringVar(&keyEnv, "api-key-env", "", "")
	fs.BoolVar(&noUsage, "no-usage", false, "")
	fs.BoolVar(&allowPrivate, "allow-private", false, "")
	fs.BoolVar(&allowLoopback, "allow-loopback", false, "")
	fs.BoolVar(&noColor, "no-color", false, "")
	fs.BoolVar(&live, "live", false, "")
	fs.BoolVar(&noLive, "no-live", false, "")
	fs.StringVar(&jsonOut, "json", "", "")
	fs.StringVar(&mdOut, "md", "", "")
	fs.StringVar(&htmlOut, "html", "", "")
	fs.StringVar(&csvOut, "csv", "", "")
	var outputs stringList
	fs.Var(&outputs, "output", "")
	fs.Var(&outputs, "o", "")
	fs.StringVar(&shareDir, "share-dir", "", "")
	fs.StringVar(&shareURL, "share", "", "")
	fs.StringVar(&cfg.Model, "m", "", "")
	fs.StringVar(&sloSpec, "slo", "", "")
	fs.StringVar(&attain, "slo-attainment", "", "")
	name := fs.String("name", "", "")
	fs.BoolVar(&help, "help", false, "")
	fs.BoolVar(&help, "h", false, "")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(a.stderr, "brench llm: %v\nRun 'brench help llm' for usage.\n", flagx.Explain(err, fs))
		return ExitUsage
	}
	if help {
		a.showHelp(llmHelp)
		return ExitOK
	}
	if fs.NArg() > 0 && cfg.BaseURL == "" {
		cfg.BaseURL = fs.Arg(0)
	}
	var err error
	if cfg.Concurrency, err = parseConcurrency(conc); err != nil {
		fmt.Fprintf(a.stderr, "brench llm: %v\n", err)
		return ExitUsage
	}
	cfg.SLO = sloSpec
	if attain != "" {
		v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(attain), "%"), 64)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench llm: invalid value %q for --slo-attainment: want a percentage, for example 99%% or 95\n", attain)
			return ExitUsage
		}
		cfg.SLOAttainment = v
	}
	cfg.DurationSeconds = int((dur + time.Second - 1) / time.Second)
	cfg.TimeoutSeconds = int((timeout + time.Second - 1) / time.Second)
	if promptFile != "" {
		b, err := os.ReadFile(promptFile)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench llm: %v\n", readErr(promptFile, "--prompt-file", err))
			return ExitUsage
		}
		cfg.Prompt = string(b)
	}
	allowPrivate = allowPrivate || strings.EqualFold(a.getenv("ALLOW_PRIVATE"), "true")
	allowLoopback = allowLoopback || strings.EqualFold(a.getenv("ALLOW_LOOPBACK"), "true")
	opt := llm.Options{AllowPrivate: allowPrivate, AllowLoopback: allowLoopback, NoUsage: noUsage}
	if keyEnv != "" {
		opt.APIKey = a.getenv(keyEnv)
		if opt.APIKey == "" {
			fmt.Fprintf(a.stderr, "brench llm: --api-key-env %s: that environment variable is empty or not set; export it first (export %s=...), or drop --api-key-env for a server without auth\n", keyEnv, keyEnv)
			return ExitUsage
		}
	}
	if err := llm.ValidateWith(&cfg, models.Limits{AllowPrivate: allowPrivate, AllowLoopback: allowLoopback}); err != nil {
		fmt.Fprintf(a.stderr, "brench llm: %v\n", err)
		return ExitUsage
	}
	targets, _, err := docTargetsAll([]outputTarget{{"--json", "json", jsonOut}, {"--md", "md", mdOut}, {"--html", "html", htmlOut}, {"--csv", "csv", csvOut}},
		outputs, llmOutputFormats, false, llmOutputUsage)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench llm: %v\n", err)
		return ExitUsage
	}
	human := a.stdout
	if toStdout(targets) {
		human = a.stderr
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 1)
	a.notify(sig)
	defer a.stop(sig)
	dash := a.startLLMLive(live, noLive, noColor, human == a.stderr, cfg) // nil unless the live view is on (live_llm.go)
	go func() {
		select {
		case <-sig:
			dash.interrupt()
			cancel()
		case <-ctx.Done():
		}
	}()
	if dash != nil {
		opt.Observe = dash.observe
	} else if a.termCaps(human).TTY {
		width := a.lineWidth(human)
		opt.Progress = func(level, done, c int) {
			line := fmt.Sprintf("  level %d/%d (concurrency %d): %d requests done", level+1, len(cfg.Concurrency), c, done)
			if width > 0 && len(line) > width {
				// Cut to the terminal: a wrapped line stacks on every "\r".
				line = tui.TruncatePlain(fmt.Sprintf("  level %d/%d c=%d: %d done", level+1, len(cfg.Concurrency), c, done), width)
			}
			fmt.Fprintf(human, "\r%s", line)
		}
	}
	run := llm.Run(ctx, cfg, opt)
	dash.close()
	run.Name = *name
	run.ID = fmt.Sprintf("llm-%d", run.CreatedAt.UnixNano())
	if opt.Progress != nil {
		if noColor || a.getenv("NO_COLOR") != "" || a.getenv("TERM") == "dumb" {
			fmt.Fprintf(human, "\r%-78s\r", "") // clear the progress line without ANSI escapes
		} else {
			fmt.Fprint(human, "\r\033[K")
		}
	}
	// The terminal shows the run as written files do: never the base URL's
	// login or key (a screen gets shared, recorded and pasted too).
	safe := run
	safe.Config.BaseURL = loadtest.RedactURL(safe.Config.BaseURL)
	llm.WriteText(human, safe)

	code := ExitOK
	switch run.Status {
	case "failed":
		code = ExitRunFailed
	case "cancelled":
		code = ExitInterrupted
	default:
		if llmAllFailed(run) {
			code = ExitAssertions // as brench run: a script must not read it as a pass
		}
	}
	for _, t := range targets {
		if err := a.writeOutput(t.path, func(w io.Writer) error { return writeLLMOutput(w, t.format, safe) }); err != nil {
			fmt.Fprintf(a.stderr, "brench llm: %v\n", writeErr(t.flag, t.path, err))
			return ExitRunFailed
		}
	}
	if shareDir != "" {
		if _, err := WriteShareDir(shareDir, share.Doc{Kind: share.KindLLM, LLM: &run}); err != nil {
			fmt.Fprintf(a.stderr, "brench llm: --share-dir %s: %v\n", shareDir, err)
			return ExitRunFailed
		}
	}
	if c := a.shareAfterRun(shareURL, share.Doc{Kind: share.KindLLM, LLM: &run}); c != ExitOK {
		return c
	}
	return code
}

// llmAllFailed reports whether the sweep sent requests and every one failed.
func llmAllFailed(r models.LLMRun) bool {
	var reqs, failed int64
	for _, l := range r.Levels {
		reqs += l.Requests
		failed += l.Failed
	}
	return reqs > 0 && failed == reqs
}
