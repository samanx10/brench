# Handoff: s13-term (branch `s13/term`, from `sprint12` 8caf183, Windows)

Status: **done** 2026-12-26. Windows 11, Go 1.27.5. Local commits only, not pushed, no AI trailers.
Servers I started (scripts/target 127.0.0.1:19660, grpctarget 19661, `brench agent --listen` 19662) are all stopped by PID.

## Commits

| Hash | What |
|---|---|
| 9e26ea5 | `fix(cli)`: errors, notes and hints wrap on words at the terminal width. `internal/cli/termwrap.go` `msgWrapper` is installed on stderr in `App.Main` only when stderr is a real console (`wrapStderr`). It wraps complete plain lines with a 2-column hanging indent and keeps quoted `'brench ...'` spans and number+unit together. These pass through untouched: partial writes (prompts), `\r` lines, non-SGR escapes (dashboard), `::` GitHub commands, and a line that is one `brench ... -x` command. Width = `lineWidth` (size-1, fallback 80). Files, pipes and CI are never wrapped. New `tui.File(w)` unwraps it for `tui.Detect`, `Screen.cols`, `termCaps`, `liveSize`, `lineWidth`, `progress.width` and `isTerminal`. |
| d6497c9 | `fix(cli)`: the report reflows at any known width (the long footer hard-wrapped at 120). `--baseline` is now a report section (`printer.baseline`, before What this means). It used to print after the footer at column 0. |
| adaf2f4 | handoff at the pause |
| 65cba41 | `fix(cli)`: in the distributed narrow progress line, the Ctrl-C note started at column 60 ("…S" / "topping agents"). The line is now cleared first. "1 agent", not "1 agents". |
| f247662 | `fix(cli)`: the `brench import` unknown-format error is written as whole lines (the wrapper only wraps complete lines). |
| e3fb7db | `fix(cli)`: report prose (sentences, findings, verdict, Baseline) is wrapped at the terminal width as it is written: `printer.tw` = min(74, width-4) when the width is known. reflow had merged the baseline metric lines into one paragraph at 60. reflow now treats multi-byte bullets (· ✓ ✗ ⚠) as list items; it compared the first *byte*. Golden `internal/cli/testdata/report-baseline-{80,60}.txt` (`go test ./internal/cli -run Baseline -update`). |
| ce6c426 | `fix(cli)`: `brench init` drops arrow/function-key escapes and control characters from answers (`cleanAnswer`). End of input says "input ended (Ctrl-D, or Ctrl-Z then Enter on Windows); nothing was written ...". |
| 5fe2ce7 | `feat(cli)`: new `internal/cli/help_topics.go` with `brench help stages / slo / checks (check) / data / metrics / baseline`. An unknown topic gets "did you mean 'brench help slo'?" plus the command and topic lists. Completions offer topics after `help` (bash/zsh/fish/powershell). Help pages print through reflow (`showHelp`). Run help groups: Basics (the request), Load shape, Test data and checks, Advanced: TLS, Advanced: connection, then Thresholds, Baseline, Output, Safety. Examples added for quickstart and share-server. `help_examples_test.go` parses every Examples line of every page and topic with the command's own parser (run/gate/init/report/quickstart), or checks its flags against the page. Nothing runs. |
| ef46180 | `fix(cli)`: `--no-color` was ignored by the progress line, which kept its cyan bar; now honoured. `plain_output_test.go`: piped run/quiet/vs/usage error/help/init, NO_COLOR and --no-color on a terminal, TERM=dumb, GITHUB_ACTIONS. Off a terminal: no ESC and no `\r`. On a terminal: no colour SGR. `::error` is present and the step summary is clean. |
| 36b6649 | `chore(release)`: mangen regenerated; `brench.1` gains `TOPIC: ...` sections. |
| 4da6b70 | `docs`: cli.md (help topics, terminal width, init keys, renamed run sections, completion), config.md anchor `cli.md#advanced-tls`; site regenerated. |

## Evidence

- ttycheck matrix at 60/80/120, Ctrl-C at 7 s (scripts in scratchpad `s13-term/`: `matrix.sh`, `runmatrix.sh OUT [prefix]`, `analyze.sh OUT`). Covered: run closed, rate + SLO miss (stall), stages, checks + data + `checks` SLO, baseline + fail-on-regression, 503 errors, vs, ws echo, grpc unary, distributed (1 TCP agent). All PASS: in place, live width, report, exit 130. 0 full-width lines in every final transcript after the fixes (a4/, a5/).
- Errors at 60/80: ws echo without message and `--concurency` wrap on words (before: "add --m" / "essage").
- Help at 60: flag descriptions hang under their column. Example commands stay whole, so the terminal wraps them; that is deliberate, because a word-wrapped command would no longer copy as one line.
- Init in ConPTY (NO_COLOR, 0 colour sequences), all at 60/80/120:
  - Enter on every default: PASS.
  - left/right arrows at the menu and the URL: file correct.
  - Ctrl-Z+Enter at the URL: exit 2, new message, no file.
  - `^D` typed at the menu: cleaned, so the default is used.
  - Not tested: Windows up arrow recalls the previous answer (console history, native behaviour, documented).
  - Non-TTY: `brench init < /dev/null` gives exit 2 with a hint. `init --yes URL` piped: file written, exit 0. A second run without `--force`: exit 2.
  - ttycheck's last expect sometimes misses at exit (the text is in the transcript): a harness race, not brench.
- Piped binary checks (run, GITHUB_ACTIONS, vs, ws, grpc, quickstart, init, dist, help, usage error): 0 ESC, 0 CR. With NO_COLOR, --no-color or TERM=dumb on a ConPTY: 0 colour sequences.
- gofmt clean, `go vet ./...` and scripts/ttycheck vet clean, `go run ./scripts/mangen -check` ok, `go run ./scripts/sitegen -check` 53 ok.
- Full `go test ./... -count=1` (once, at the end): every package ok, exit 0.

## For the integrator

- Merge conflicts are likely in help text (`runHelp` blocks moved: Basics now before Load shape; headings renamed) and single-line `fmt.Fprint(a.stdout, xHelp)` → `a.showHelp(xHelp)` changes in each cmd file. Rerun `go run ./scripts/mangen` and `sitegen` after merging other workstreams' help edits. `TestHelpExamplesParse` will flag any new example whose flags do not parse.
- Files outside cli ownership: `internal/tui/term.go`, `internal/tui/screen.go` (unwrap only), `scripts/mangen/main.go` (topics in brench.1).
- `newProgress` gained a `noColor` parameter (one caller).

## Left / ideas

- TERM=dumb gets no word-wrapping (treated as not a terminal); its terminal wraps hard.
- Help groups beyond run (ws/grpc/llm keep one "Flags:" list plus "every run flag works").
- Baseline note wording "rate=0" for a closed-loop baseline comes from internal/baseline; left alone.
- An unbreakable token (a long URL) still hard-wraps; nothing to do short of truncation.
