# s7-filmfix handoff

Branch `s7/filmfix`, cut from `sprint7`. Six product bugs found while making the launch films. Not merged.

## Commits

| Commit | Fix |
|---|---|
| c95d90c | fix(render): vs poster, OG card and badge lead with the verdict's headline metric |
| 551f2f7 | fix(render): print p-values to two significant digits, never rounded across 0.05 |
| 292aca6 | docs: case study gate section matches the interleaved, Holm-adjusted gate |
| 82182cf | fix(cli): --share-dir help names badge.png, which it already writes |
| 93edb6c | fix(tui): constant-rate readout labels completions and names the target |
| e2c6028 | fix(cli): brench vs table aligns by runes and sizes label columns to the terminal width |

## Per bug

1. **vs headline always p99: reproduced.** New fixture `internal/render/testdata/vs-throughput-headline.json` (p99 not significant, throughput significant, the verdict's choice). Before: OG card said "No significant difference at p99". After: "Rust is 2.9× the throughput", the same metric `compare.Verdict` picks (first significant of p99, throughput, p50, else p99). The non-significant rule is unchanged (vs-no-difference goldens did not change). New goldens `vs-throughput-headline.*`, plus `TestVsHeadlineFollowsVerdictMetric`. The pick is mirrored in `render.headlineMetric` because render must not import compare (it would pull in the engine).
2. **p = 0.05 for 0.0531: reproduced** (the "before" OG of the new fixture printed `p = 0.05`). New `stats.FormatP`: two significant digits, `< 0.001` below 0.001, and rounding never carries a value across 0.05 (0.0531 → 0.053, 0.0499 → 0.049). Used by render (OG, poster, badge, md, html) and by compare (verdict sentence, terminal `p` column). Golden diff is only p strings: `0.002` → `0.0022` (26×) and `1.00` → `1.0`. Tests: `TestFormatP`, `TestFmtPNeverRoundsAcrossAlpha`.
3. **Case study gate section stale: reproduced** (said the gate is never interleaved and that interleaving is a roadmap item). Rewritten from `docs/ci.md`, `internal/cli/cmd_gate.go` and `internal/gate`: two modes, interleaved `--baseline-target` recommended, 8 rounds default, Wilcoxon signed-rank on paired ratios, gated p50/throughput/errorRate Holm-adjusted. The two historical sequential runs are kept and labelled as sequential and pre-Holm. `go run ./scripts/sitegen -check`: up to date, links ok. No unit test (docs only); sitegen check is the check.
4. **--share-dir PNGs: did not reproduce.** Real binary against `scripts/target` on 127.0.0.1:18740 with `--allow-private` wrote poster.png (1080x1350), og.png (1200x630) and badge.png (328x40) next to the SVGs. The only untruth was the help listing `badge.svg` without `badge.png` (run, vs and llm help). Fixed the text; `TestShareDirHelpNamesEveryFile` checks every help against `shareFiles` (fails on the old text), `TestWriteShareDirRunWritesPNGs` checks the files.
5. **Rate overshoot "1,267 / 1,000 req/s": reproduced by code** (`statRows` printed completions over target). New `rateReadout`: on constant-rate runs the cell is labelled `completed` and reads `1,267 req/s · target 1,000 catching up` (yellow) above 105% of target, yellow below 95%. Closed-loop runs keep `rate`. Covers the dist live view too (same renderer). TUI goldens updated (24 files: label and value text; at 60/80 columns the first stat row now wraps one cell per row). `TestRateReadoutAfterStall`.
6. **vs terminal table misaligned and truncated: reproduced.** Header labels were clipped to 12 runes in 11-wide columns (header shifted right), `%15s` counted bytes so `0.32x–0.36x` came out 2 columns short, and labels like `candidate-pr42` were cut even at 120 columns. `TextOptions.Width` (0 = 80; `brench vs` passes the terminal width), rune-aware padding, value columns sized to the labels within the width. Goldens `internal/compare/testdata/vs-text-80.txt` and `vs-text-120.txt`; the test also checks no line exceeds the width and right-aligned columns end under their headers.

## Checks

- gofmt clean, `go vet ./...` clean, `golangci-lint run ./...`: 0 issues.
- `go test ./... -count=1`: all ok.

## Leftovers

- The verdict sentence in compare also uses `FormatP`, so it now prints `p = 0.0022` where it printed `p = 0.002`. No golden outside render changed.
- Bug 6 is in `internal/compare/render.go` (no owner listed in AGENTS.md; touched minimally) plus one line in `internal/cli/cmd_vs.go`.
- The web UI live rate was not checked for the same overshoot; only the terminal views were in scope.

Status: done
