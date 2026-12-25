# Handoff: s11-ux (branch `s11/ux`, from `sprint10`, Windows)

Status: done. Date 2026-12-26. Windows 11, Go 1.27.5, node 22. Local commits only, no AI trailers, not pushed.
Servers (all mine, all stopped by PID): scripts/target 127.0.0.1:19260, `brench serve` before (sprint10 build) 19261 and after 19262 (`--allow-private`), scripts/fakellm 19263, grpctarget 19264.

## Commits

| Hash | Commit |
|---|---|
| 584cd80 | feat(ui): plain-English live line in the web live view (insights.LiveStatus, sent in the live WS frames) |
| 4781c06 | fix(ui): field hints and help notes no longer take the label's weight and colour |
| 3f9cb97 | fix(ui): a second start while a run is going is refused; a replaced live view stops listening |
| 248f273 | feat(ui): help buttons leave the tab order; Ctrl+/ opens a field's note, Esc returns to the field |
| a4c9471 | feat(ttycheck): `script` subcommand (expect/send steps); ws and grpc report markers |
| 1bf21c7 | fix(cli): brench init wraps on words, names the menu numbers, cancels cleanly on Ctrl-C, writes atomically |
| bdacadf | feat(cli): report, vs, quickstart and the start screen re-wrap on words below 80 columns |
| c42efbc | fix(tui): warning lines yellow triangle + bold default text; histogram tail bright blue (goldens updated) |
| fb0cdae | feat(ui): start, follow, stop and rerun LLM sweeps from the LLM view, with the matching `brench llm` line |
| 0ab7b02 | fix(ui): theme follows a system light/dark change until one is picked |
| 30d8786 | docs: web UI guide (live line, help key, LLM form, `live` frame field); site regenerated |

## Items

1. **Live line.** `insights.LiveStatus(Live) LiveLine{ID, Tone, Text}` (new `internal/insights/live_line.go`); LiveHint refactored onto `liveProblem` (TUI text unchanged). New additive `Live` fields `Total, Failed, P99Ms, Completed, Lag` (TUI does not set them). Order: errors (bad) > `behind` (completions < 90% of target while the newest window trails the clock by >= 3 s: windows count by due time, so a backlog still reads the target; found in the browser, where the first version said "as planned" at 93 of 200 req/s) > LiveHint rate/latency (warn) > planned / catchup / below / running. Server (`websocket.go`): per-connection window history (seeded from `Engine.Live()` for a late connection), completions/s from the totals, staged runs compare with the schedule's current rate, recomputed only when a new window closes, frozen once the run is stopping or past its duration. Frame field `live` (additive; documented in web-ui.md, not in report-schema.md since it is a WS frame field, not the result schema). Page: `applyLiveLine` writes DOM only on change, announces only rule changes, reserved line height, colour transition covered by the global reduced-motion rule.
2. **Help buttons.** `tabindex=-1` on every `?`; Ctrl/Cmd+/ from inside a field toggles its note, Esc closes and returns focus to the field; controls carry `aria-keyshortcuts`; `?` overlay row + footer; `:focus-within` cue on the field's `?`. "Try:" is now DOM text, so the accessible description reads "... arrive. Try: ..." (it was CSS content). Run form tab stops 59 -> 37 (22 help buttons removed); Name -> URL is 3 Tabs (was 6).
3. **ConPTY.** `ttycheck script -steps FILE [-want-exit N] [-want-color yes|no] [-env K=V] -- cmd`. Init driven at 60/80/120 with NO_COLOR (0 colour sequences): wrong menu answer, bad scheme, backspace, left-arrow edit (rate 25{left}0 -> 205 in the file), defaults: PASS. Ctrl-C at the URL question: was exit 2 "no answer (input closed); use flags with --yes" (or 0xC000013A), now "cancelled; nothing was written." exit 130, no file, 5/5 repeats. Found and fixed: prompts and notes hard-wrapped mid-word at 60/80 (now word-wrapped with hanging indent), menu error "unknown --mode "9"" (now names 1-7). Plain `brench` and `brench quickstart` at 60/80/120: start screen redesigned to fit 80 (was 91 wide), everything reflowed below that.
4. **TUI/report.** Matrix via `ttycheck run` at 60/80/120: http closed, http rate (stall), ws echo, grpc unary, grpc server-stream, `--slo` miss, `--stages`, `vs`: all PASS (vs exits 0 when it finishes before the Ctrl-C, so its exit check is the only "fail"). The live dashboards were already fine; the final report, vs report, quickstart and start screen were laid out for 80 and the terminal broke lines mid-word at 60. New `internal/cli/reflow.go` (`ReportOptions.Width`, `printReflowed`): re-wraps only too-wide lines, under the last column, joins sentences the 74-col writer split, keeps number+unit and `brench ...` commands whole, moves a far-right column (section hints, phase descriptions) to its own line. vs below 76 columns drops the 95% CI and p columns and says so (new golden `vs-text-60.txt`; 80/120 goldens unchanged). Contrast: yellow warning sentences (about 2:1 on common light themes) are now a yellow triangle + bold default-colour text; blue (34, about 2.6:1 on dark) -> bright blue 94. Colour goldens updated deliberately (21 `*.color.txt`, plain goldens untouched).
5. **LLM view.** Checked 1440/375, light/dark, keyboard, against fakellm: the view had no way to start a run although `POST /api/llm` exists. Added a **New LLM run** form (base URL, model, levels, seconds or requests per level, prompt set or own prompt, max tokens, name; remembered in localStorage), live CLI line, client checks with focused `aria-invalid` errors, a follow view (plan, time so far, Stop, focus on the heading), a **Run again…** button on reports. Full sweep 1,4 x 3 s against fakellm: report renders, 0 console errors, no horizontal overflow at 375 (scrollWidth 360).
6. **Quick wins found as a first-time user** (all fixed unless marked):
   - Field hints rendered as heavy as labels (`.field > span` matched the hint and the help note).
   - Starting while a run was still draining replaced the live view with a 409 error while the old socket kept writing into a missing DOM (TypeErrors).
   - Theme ignored a system dark/light change after load.
   - `brench vs` / `run` notes ("--duration is ignored by vs ...") hard-wrapped; now `printWrapped`.
   - Not fixed: history shows `/status?code=redacted` - the audit's query redaction treats `code` as a secret (OAuth codes are), so a URL like `/status?code=503` loses its meaning in history. Worth an allowlist decision.
   - Not fixed: the LLM verdict says "TTFT p50 201ms" (no space; Go `internal/llm` wording) and the per-level phone cards put "TTFT P50 MS" on its own line.
   - Not fixed: the live line's p99 (insights fmtMs, 3 significant digits: "17.5 ms") sits above the page's "p99 17.49 ms" (fmtMs 4 digits).
   - Not fixed: a CLI error line longer than the terminal (e.g. "websocket echo mode needs a message...") still hard-wraps.

## Files outside UI ownership (minimal, listed for the integrator)

`internal/insights/live.go` (+ new `live_line.go`, tests), `internal/server/websocket.go` (+ `websocket_live_test.go`, `weblive_test.go` additions), `internal/cli/{cmd_init,cmd_quickstart,app,start_help,report,run,cmd_agent,cmd_report,cmd_vs}.go` (+ new `reflow.go`), `internal/compare/render.go` (narrow branch only), `internal/tui/{style,run}.go`, `scripts/ttycheck/*`, `docs/guide/web-ui.md`, `site/docs/web-ui.html`. Did not touch the TLS form section or the CSV button. config workstream: the web-ui.md sentence "TLS and connection options ... are CLI-only" is theirs to change.

## Evidence

- Screenshots `C:\Users\Admin\AppData\Local\Temp\claude\s\191997941827\scratchpad\s11-ux\shots\`: before-375-dark-llm.png, after-1440-live-ok.png, after-1440-light-live-ok.png, after-1440-live-behind.png, after-375-dark-live-failing.png, after-1440-help-ctrl-slash.png, after-1440-keys-overlay.png, after-1440-dark-llm-form.png, after-1440-dark-llm-running.png, after-1440-dark-llm-report.png, after-375-light-llm-form.png, after-375-light-llm-report.png.
- Terminal transcripts: `...\scratchpad\s11-ux\tty\` (init-rate-{60,80,120}, init-ctrlc-{60,120}, plain-*, quickstart-*, steps files) and `...\scratchpad\s11-ux\tui\` (`<run>-{60,80,120}-{live,final}.txt` + .ansi).
- Tests: `TestLiveStatus`, `TestLiveSnapshotCarriesLiveLine`, `TestWebLiveLine`, `TestWebHelpKeyboardPath`, `TestWebLLMFormCli`, `TestInitWrapsToTerminal`, `TestInitCtrlCWritesNothing`, `TestReflow*`, `TestStartScreenFits`, `TestRenderTextNarrowGolden`, ttycheck `TestKeysAndSteps`, `TestPlainJoinsRepaintsAndFindsColour`.
- gofmt clean, `go vet ./...` clean (and scripts/ttycheck), `go run ./scripts/sitegen -check` 52 ok, full `go test ./... -count=1` all ok (exit 0).

## Notes

- `reflow` is heuristic (prose join needs the line to be >= 68 wide and not end a sentence). If the report gains a layout with columns that start at a previous line's text column, check it at 60 with ttycheck.
- `ttycheck script` sets env with `os.Setenv` in its own process (CreateProcess inherits); `-dir` chdirs. One working dir is shared by all widths, so wizard scripts that write a file should run one width per invocation (see the steps files).
