# Handoff: s14-term (branch `s14/term`, from `sprint13` 1331d55, Windows)

Status: **done** 2026-12-26. Windows 11, Go 1.27.5. Local commits only, not pushed, no AI trailers.
Server I started (scripts/target on 127.0.0.1:19840) is stopped.

## Commits

| Hash | What |
|---|---|
| f3310bc | `fix(cli)`: TERM=dumb wraps on words. `lineWidth` returns `dumbWidth` (79) on a TERM=dumb terminal; `wrapStderr` no longer skips dumb. `termCaps` still says no TTY, so no redraws or colour. The distributed progress line and the llm progress line now check `termCaps(...).TTY` instead of `isTTY`, so they do not `\r`-redraw on dumb. `TestDumbTerminalWrapsAt80`. |
| 8674ad2 | `fix(cli)`: a token too long for a continuation line (a URL, a path) gets a line of its own and is never split. `longToken` in reflow.go is used by `reflowLine` and `wrapMessage`. The token starts at the continuation indent if it fits there, further left if that makes it fit, otherwise at column 0 (where the terminal breaks it, and it still copies whole). `printWrapped` and `initWrap` shift such lines left the same way. `TestReflowLongTokenOwnLine`, `TestMsgWrapperLongTokenOwnLine`. |
| 7d77d64, dfb5cfb | `fix(gate)`: the load warning reads `baseline "GET URL, closed loop, 4 workers, 3s"`. New exported `gate.LoadText`; `baseline.loadText` now calls it (baseline already imports gate). The two case-study captures `docs/case-studies/is-it-faster/gate/sequential-run-{1,2}.txt` quote the new wording, with a note in `is-it-actually-faster.md`. `reference-tools/raw` is untouched. `TestConfigWarningSpeaksPlainly`. |
| c0cff9e, c695149 | `feat(cli)`: ws, grpc and llm help are grouped. ws: Basics (the messages), Load shape, Output, Safety. grpc: Basics (the call), Message types, Load shape, Connection, Output, Safety. llm: Basics, Load shape, Output, Safety. ws and grpc list the run flags that matter most and say which run flags they refuse (-m, -b, --body-file, -f). `ws/grpc -h` now goes through `showHelp` (it was a raw Fprint). Man pages regenerated. `TestProtocolHelpIsGrouped`. |
| 7872286 | `feat(cli)`: `brench help` adds a "New here?" line (quickstart, then init) and a Help topics list, and the curl row is aligned. `TestHelpLinksExist`: every `docs/`/`examples/` path in every help page, topic, start screen and glossary exists, a `(Section)` after a .md path is one of its headings, and every `brench help X` is a command or topic. `TestMainHelpListsTopics`. |
| 979d64b | `fix(cli)`: quickstart's "What these numbers mean" rows share one meaning column (they were misaligned). The `--both` lines are aligned, the run note says "5 s", and the last next step has a description. The start screen now reads "how long your users wait". getting-started.md snippet updated. |
| 588bcb1 | `fix(cli)`: init's YAML comments line up whatever the value width (`kv` helper). With `-o -`, the next steps say the config went to stdout; they used to say "Run it: brench run -f brench.yaml" as if a file had been written. The not-a-terminal hint is reworded. |
| bfc119e | `fix(cli)`: doctor findings and advice wrap under their own column on a terminal; before, they were never wrapped and broke mid-word at 80. Files and pipes are unchanged. A Next line follows the verdict: check a target, contact your own server once (`brench doctor URL --allow-private`, as a copyable command line), or run a first benchmark of the target. Wording: "1 warning", not "1 warning(s)". The clock step prints as `0.332 ms`. `TestDoctorWrapsAndSaysWhatNext`. Two tests that built `&App{}` without `isTTY` got one. |
| 3fd3fb4, e4d3fc8 | `fix(cli)`: the closed-loop Coordinated omission section ends with `--rate R (about 70% of the N req/s reached)` instead of `--rate N`, using new `insights.NiceRate`. Not shown for subscribe (gap) runs, or when 10% or more of requests failed. `TestClosedLoopSuggestsARate`. |
| 118e8a1, 2f1987f | `feat(cli)`: after the private/loopback safety error, `brench run` prints "If the server is yours:" and the same command with `--allow-private`, shell-quoted (`privateRetry`). Only for plain HTTP runs (`a.baseConfig == nil`), not ws/grpc. `TestPrivateTargetPrintsRetry`. |
| 087caa2 | `docs`: cli.md (terminal width: long tokens and TERM=dumb; grouped help; doctor's next step), reading-results.md; site regenerated. |
| 23f4b6d | `fix(cli)`: doctor timed its probe with `time.Now`, which steps 0.5-2 ms on Windows, so a loopback connect read "connected in 0 ms". It now uses `internal/clock` (QueryPerformanceCounter there). `shortMs` prints "under 0.001 ms" below 1 µs, never 0. `TestShortMsSubMillisecond`. A real loopback probe now reads "connected in 5.58 ms, GET answered 200 in 4.72 ms". |
| c90203e, 24bcdd9 | Help examples fit 80 columns where they can: every run and ws example, and grpc's first. Shorter hosts (example.com), the `--slo`/`--save-baseline`/`--content-type` extras dropped, 2-space description gaps. `TestHelpExamplesParse` passes; man pages regenerated. |
| 30e4d3e | `docs`: cli.md lists run's Basics before Load shape, like the help. |

## Evidence

- Full beginner path checked against a real binary (scripts/target on 19840):
  - `brench` start screen, `help`, `help ws/grpc/llm`, `doctor` (with and without a URL, `--allow-private`, `--offline`), `quickstart` (and `--both -d 2s`), `init --yes`, `init -o -` and `init < /dev/null`.
  - `brench URL` blocked and allowed, a DNS failure, connection refused.
  - ttycheck ConPTY at 80 columns: run report, help, help ws/grpc/llm, doctor, start screen, and interactive `brench init` (Enter on every default: PASS, widest line 78 of 80, 0 colour).
  - The only lines over 79 columns are Examples commands, which are kept whole on purpose.
- TERM=dumb in ConPTY at 120 columns: help run and a run wrap at 79. The only longer lines are Examples commands. No colour.
- gofmt clean, `go vet ./...` clean, `go run ./scripts/mangen -check` ok, `go run ./scripts/sitegen -check` 53 ok.
- Full `go test ./... -count=1`: at 2f1987f, 29 packages ok, exit 0; again at 30e4d3e after the follow-ups: 29 packages ok, exit 0.

## For the integrator

- Files outside cli: `internal/gate/gate.go` (LoadText), `internal/baseline/baseline.go` (uses it), `internal/insights/format.go` (NiceRate wrapper). Docs: case-study gate captures.
- Help text moved in `cmd_proto.go` (wsHelp, grpcHelp), `cmd_llm.go`, `app.go` mainHelp. After merging other help edits, rerun mangen and sitegen. `TestHelpLinksExist` flags any new help pointer to a missing page or heading.
- `writeDoctor` now takes `(w, rep, width, target)`.

## Left / ideas

- Still over 80 columns: 5 grpc examples (method names such as `brench.target.Target/Stream` plus `--plaintext --allow-private`) and 2 llm examples (base URLs). They cannot shrink without losing meaning, so they stay whole; the terminal wraps them and they still copy as one line.
- Help still prints `docs/...` repo paths. The Pages workflow (`.github/workflows/pages.yml`) only deploys `site/` once Pages is enabled in the repo settings. `curl https://samanx10.github.io/brench/` and `.../docs/guide/config.html` both returned 404 on 2026-12-26, so help has no live web URL to point at. Once Pages is live, map each `docs/guide/X.md` to `https://samanx10.github.io/brench/docs/X.html` (site/docs is flat: e.g. `site/docs/config.html`) and extend `TestHelpLinksExist` to check the site page.
- The verdict line for a closed loop still says "--rate N shows it" (short on purpose; the CO section has the number).
