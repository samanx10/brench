# Handoff: s4-release (branch `s4/release`)

Date: 2026-12-24. Base `e2d2e09`. Windows dev box (i5-1135G7, 8 threads), Go 1.27.5, Docker Desktop 29.9.2 (WSL2). Committed locally only: nothing pushed, tagged, published or logged in to.

Raw evidence (logs, checksums, generated cask/scoop, benchmark output) is in `.agents/handoff/s4-release-evidence/`. Local paths in it are replaced with `<scratch>`/`<worktree>`.

## Landed

| Hash | Commit |
|---|---|
| a9e3b83 | fix(engine): publish the run context under the lock so Stop during start is not lost |
| d897232 | fix(tui): keep the live dashboard from wrapping in narrow terminals |
| 350307f | test(tui): ConPTY harness that checks the live dashboard in a real pseudo-console |
| e21b6e0 | build(release): fixed mode and commit time for the docs in release archives |
| 77064e3 | fix(install): name the URL when a download fails in install.ps1 |
| 58ad821 | fix(ttycheck): redact the window title ConPTY puts in captured streams |
| (last) | docs: Linux and Windows benchmark reruns; this handoff and its evidence |

Final checks at 58ad821, all on Windows:
- `gofmt -l` is clean, and `go vet ./...` is clean for the root module and for `scripts/ttycheck` (including `GOOS=linux`). `go build` works.
- `go test ./internal/tui` and the cli tests matching `Live|RunFrame|RateMeter|TestRun` pass.
- `./internal/loadtest` fails timing tests while the host is at 100% CPU again; the culprit was not identified. Run alone, 11 of 12 pass, and `TestReportV2Sections` fails 1 of 3. The base `e2d2e09`, run the same way just after, failed 4 of 12, so these failures are load, not this branch.

Files outside cli ownership, kept minimal:
- `internal/loadtest/engine.go` (+8/-2) and `engine_test.go`: engine owner.
- `internal/tui/screen.go` (+27) and new `screen_test.go`: tui. The other agent working on distributed rows should merge cleanly. Only `Screen.Draw`'s row count changed, plus two new helpers at the end of the file.

## 1. `-race` and the Linux suite

All runs were in `golang:1.27.5`, with the repo mounted read-only and copied to `/src`.

- **Run 1** (base `e2d2e09`, while a goreleaser snapshot ran alongside): **1 data race.** `Engine.Start` wrote `e.cancel` (engine.go:133) after unlocking, while `Engine.Stop` read it under the lock (engine.go:199). It was hit through `compare.Runner.Stop` in `TestVsStopKeepsFinishedRounds`; the trace is in `race-run1-before-fix.txt`.
  - Root cause: a Stop that arrived while the engine was still "starting" saw no cancel func, and then Start overwrote the stopping status with running, so the run went on for its whole duration.
  - Fix: create the context while holding the lock, cancel it if validation fails, and only switch to running if nothing stopped the run meanwhile.
  - Regression test: `TestEngineStopWhileStarting` (20 Start/Stop races).
- **Run 2** (after the fix): 0 races (`linux-tests-and-race-run2.txt`).
  - The plain Linux suite `go test ./... -count=1` **passed in full** (exit 0).
  - `-race ./...` had timing failures only: gate noise, vs p-value, dist rate, and constant-rate counts, with loopback latencies in **seconds**. Those are race slowdown × 8 packages in parallel × a loaded host.
- **Run 3** (`-race -p 1`): 0 races. Everything passed except 7 timing tests in `internal/loadtest`.
  - Rerun alone, they pass 3 of 3, apart from `TestConstantRateRamp` (395 of 400 sent) and `TestReportV2Sections` (4388 of 5000) once. The host was at 100% CPU from another process at the time (see "Environment" below).
- **Verdict:** one real race, fixed. No race in 2 full runs after the fix. The remaining failures are the known load-sensitive tests from the board, made worse by race instrumentation.

## 2. goreleaser snapshot

The first complete snapshot ran on a scratch clone with goreleaser 2.20.7 (`goreleaser/goreleaser:latest`), command `release --snapshot --clean --skip=publish`. It **succeeded** in 26m54s (`goreleaser-snapshot.log`); the time went to slow I/O on the Windows bind mount.

- **Archives:** six of them, named `brench_0.0.1-next_{linux,darwin}_{amd64,arm64}.tar.gz` and `brench_0.0.1-next_windows_{amd64,arm64}.zip`. Each holds the binary at the root plus LICENSE, README.md and CHANGELOG.md. These are exactly the names and layout that `install.sh` and `install.ps1` build. The snapshot version is `0.0.1-next` because the repo has no tags; a `v0.2.0` tag gives `brench_0.2.0_...`.
- **Checksums and SBOMs:** `checksums.txt` uses the `sha256  name` format. There is one SPDX-2.3 SBOM per archive (syft 1.57.2), listing gorilla/websocket v1.5.3, x/time v0.5.0, yaml.v3 v3.0.1 and stdlib go1.27.5.
- **Homebrew cask** (`brench.rb`): renders `postflight_steps do on_macos do run "/usr/bin/xattr" ... "{{staged_path}}/brench"`.
  - I briefly switched it to the old `install:` hook. `goreleaser check` flags that hook as deprecated (since 2.19), and the goreleaser docs give the existing `install_steps` + `on_macos` + `run` + `{{ .StagedPath }}` form as the replacement, so I reverted it and kept the original.
  - Still not tested on a Mac with `brew`.
- **Scoop:** the manifest has amd64 and arm64 entries.
- **Download URLs:** in the snapshot they point at `releases/download/v0.0.0/` (no tag); with a real tag they point at that tag.
- **Images (`dockers_v2`):** both built (`0.0.1-next-{amd64,arm64}` plus `latest-*`).
  - amd64: `version` prints `brench v0.0.1-next (commit e2d2e09, ..., linux/amd64)`, the user is `nonroot`, the OCI labels are set, and `/health` on 127.0.0.1:18352 returned version, commit and goVersion.
  - arm64: `version` runs under qemu.
  - I deleted the images afterwards.
- **Fixed:** the docs inside the archives were mode 0777 when built from a Windows checkout. They are now `info: {mode: 0644, mtime: CommitDate}`. A second snapshot (`--skip=publish,docker`, 4m52s) showed 0644 in both the tar.gz and the zip. `goreleaser check`: valid, no deprecations.
- **Not a bug, but note:** inside the container the scratch clone reads as dirty (Windows file modes), so the SBOM's module version ends in `+dirty`. A Linux CI checkout will not do this.

**install.sh** ran against the real snapshot archives, served by `caddy file-server` on a Docker network (`install-sh.log`).

| Environment | What was tested | Result |
|---|---|---|
| Alpine 3.21 (busybox wget) and Debian trixie (curl) | root to /usr/local/bin; user to ~/.local/bin, with the PATH note; `--dir` with `BRENCH_VERSION`; version given without the `v` | ok |
| Alpine 3.21 and Debian trixie | tampered checksums.txt | exit 1, nothing installed |
| Alpine 3.21 and Debian trixie | unknown version (404) | exit 1 with the URL |
| linux/arm64 Alpine (qemu) | arm64 archive picked | checksum ok, runs |

**install.ps1** ran on Windows PowerShell 5.1 against the snapshot's Windows zip, served on 127.0.0.1:18353, installing into scratch directories with `-NoPath` (`install-ps1.log`).

| What was tested | Result |
|---|---|
| `-Version`/`-Dir` | ok, version runs |
| Scriptblock form with `BRENCH_VERSION=0.0.1-next` and `BRENCH_INSTALL_DIR` | ok |
| Tampered checksum | throws, nothing installed |
| Unknown version (404) | was a bare Invoke-WebRequest 404; now `download failed: <url> (... 404 ...)`, retested |

Not tested: the user-PATH write (I did not touch this machine's PATH), and pwsh 7, which is not installed.

## 3. Live dashboard in a real terminal

`scripts/ttycheck` is its own Go module, so x/sys v0.51.0 never reaches the brench binary.

- **`run` (Windows):** starts the command in a ConPTY pseudo-console (`CreatePseudoConsole`, `STARTF_USESTDHANDLES` with no handles), types `0x03` after `-stop-after`, and records the exit code.
  - Gotcha: children inherit "ignore Ctrl-C" from a parent started by a shell or agent. The harness clears it with `SetConsoleCtrlHandler(NULL, FALSE)`; without that, brench ran to the end and exited 0.
- **`analyze`:** replays a unix `script` capture.
- **Checks**, on a small VT emulator: redraw in place (cursor moves, fewer lines scrolled than the screen height), no live cell in the last column and no wraps, the report ("Verdict" and "Responses") present after Ctrl-C, and exit code 130.

| Run | 80 cols | 120 cols |
|---|---|---|
| Windows ConPTY (= Windows Terminal path) | PASS: 38 CUP repaints, 0 scrolled, widest col 79, exit 130 | PASS: 39 CUP, 0 scrolled, widest 119, exit 130 |
| Linux `script` in golang:1.27.5 (^C typed into the pty) | PASS: 40 cursor-up, 0 scrolled, widest 79, exit 130 | PASS: 41 cursor-up, 0 scrolled, widest 119, exit 130 |

Frames are in `docs/samples/tty/`. ConPTY sets the window title to the command line, which contains the user name, so the harness now rewrites OSC titles to "brench" in the saved `.ansi` files.

**Bug found and fixed (d897232).** At 50 columns the dashboard, whose frames are at least 60 wide, wrapped every line. `Screen` rewound by logical lines, so every frame stayed in scrollback: 271 lines scrolled in 4 s and 270 wraps.

- The dashboard is now off when the terminal is 60 columns or narrower, and the progress line is used instead.
- `Screen` counts wrapped rows when it rewinds, so a window shrunk mid-run does not stack frames.
- Tests: `TestRowsCountsWrappedLines` and two `TestLiveChoice` cases.
- Rerun at 50 columns: no dashboard, 0 lines scrolled.

**Leftover (not tui, not fixed):** at 50 columns the progress line itself is wider than the terminal, so each `\r` update wraps and the updates stack (17 wraps in 4 s). It should be cut to the terminal width (`internal/cli` progress code).

## 4. Benchmarks

`docs/performance.md` has a new "Linux, `-count=10`" section and a Windows clock A/B (`bench-*.txt` in the evidence folder).

- **Linux loadtest benchmarks** (container, second and quieter batch, load 0.8 rising to 4.3): every hot-path benchmark is still at 0 allocs. `HistogramRecord` is 8.3 ns, `Record` 51 ns and `ScheduleAt` 1.8 ns. `EngineLoopback` ran at 45k req/s ± 34%, with 72-75 allocs and about 6.5 KB per request, the same as Windows. The first batch, taken while the host was at 100% CPU, was 1.5-4x slower; it is kept as `bench-linux-loaded-*`.
- **Clock A/B on Linux:** `8f86f80` against HEAD, `-c 50 -d 10s`, 10 interleaved pairs, run during the 100% CPU period: 15,776 vs 16,362 req/s, a +1.7% paired change with p = 0.69. No difference.
- **Clock A/B on Windows** (`BRENCH_CLOCK=runtime` against QPC, after the load ended):
  - one clock read: 6.7 ns vs 69 ns;
  - the clock work of one request: 154 ns vs 437 ns, so QPC adds about 0.3 µs per request;
  - end to end: 28.8k vs 32.2k req/s median, a +0.7% paired change with p = 0.88, so no measurable throughput cost.
- **Caveat, stated in the doc:** neither environment was quiet. During the first Linux batch and the first Windows A/B, another process (`burn.exe`, PID 14820, started 13:11 from another agent's scratch directory, not mine, left alone) held the host at 100% CPU. It ended at about 14:15. Later runs still shared the box with other agents. A quiet bare-metal rerun is still open.

## Environment notes for the next agent

- The **C: drive filled up** (0-200 MB free) near the end. It is not mostly my files: I deleted my clones, images, the build-cache volume and the network. If Docker or `go build` fail with "not enough space", that is the cause.
- Docker Desktop restarted once by itself mid-session, which killed my caddy container.
- The bind mount from `C:` into containers is slow; copying the repo into the container (`cp -a /ro /src`) is much faster than building on the mount.
- Ports used: 18350 (Windows target, PID 9872, stopped at the end), 18351 (target in the tty container), 18352 (image /health), 18353 (caddy), 18355 (A/B target in the container). All bound to 127.0.0.1.

## Left

1. A quiet-machine benchmark rerun (bare-metal Linux, or this box with nothing else running).
2. `brew install` of the generated cask on a Mac (`postflight_steps` and `{{staged_path}}` need a current Homebrew), and `scoop install` from the manifest.
3. Truncating the progress line in narrow terminals (above).
4. The tap and bucket repos, tokens, and the first GitHub run of ci.yml and release.yml (needs pushing, which this sprint did not do).
5. HANDOFF.md still says "-race has not run since Sprint 2". The orchestrator should update it, and tick the board's "Sprint 3 remaining" items 1-4 with this evidence.

Status: done
