# Handoff: s4-dist (branch `s4/dist`)

Status: done

Date: 2026-12-24. Windows, Go 1.27.5, no gcc (no `-race`). Cut from `e2d2e09`. Local commits only, nothing pushed.

## Commits

| Hash | Commit |
|---|---|
| a9efe81 | feat(engine): live histogram increments for distributed progress |
| 38b5862 | feat(dist): protocol v2 with live progress and TLS-pinned TCP agents |
| 991f268 | feat(cli): live dashboard for distributed runs |
| 99934f6 | feat(cli): --share-dir for distributed runs |
| 72e51fd | style(tui): gofmt the agent rows |
| 2dd9307 | fix(dist): name a TLS agent behind --agent-insecure instead of timing out |
| 709b261 | docs(dist): TLS agents, pinning, threat model, live dashboard and share-dir |
| (this) | docs(agents): s4-dist handoff |

## What landed

1. **Live dashboard for `run --agents`.**
   - Agent protocol is now **v2** (`ProtocolVersion = 2`). `progress` adds backlog, target rate, errors, status codes, histogram increments (`latency`, `service`, with `reset` meaning the full histograms) and newly published windows.
   - New engine accessors in a new file, `internal/loadtest/export_dist.go`: `Engine.LiveHistograms()` and `Histogram.EncodeSince(prev)`.
   - The controller (`internal/dist/live.go`, `Options.OnLive`, 500 ms) adds the increments per agent and merges the agents bucket by bucket. Live percentiles are exact. Live windows follow the report's rule (counts add up, the percentile is the worst agent's) and only include seconds that every running agent has published.
   - Agents send one last progress before `result`. In the test, the final live frame equals the report (count, p99 and service p99 are identical).
   - TUI: `tui.RunFrame.Agents []AgentRow` adds a table with label, address (only when it fits whole), status, rate/share, errors, p99 (dropped below about 70 columns) and clock offset (yellow above 50 ms). A failed agent shows its reason. New badges for `connecting` and `starting`, and the footer counts agents.
   - CLI (`internal/cli/live_dist.go`): same on/off rules as `run --live`. It redraws at 8 Hz between the 2 Hz updates, and Ctrl-C shows "stopping".
2. **`--share-dir` for dist runs** writes the same file set as a single run. `run --agents` now also refuses two `-` outputs, like `run` does.
3. **TLS TCP agents** (`internal/dist/tls.go`):
   - The agent uses TLS 1.3 with a self-signed ECDSA P-256 cert. It makes a new cert at every start, or loads/creates one with `--tls-cert/--tls-key` (key 0600), and prints `fingerprint sha256:…` plus a ready-to-paste controller line. The fingerprint matches `openssl x509 -fingerprint -sha256`; I checked.
   - The controller pins with `host:port#sha256:…` (per agent, overrides) or `--agent-fingerprint a,b` (global). It accepts upper case and colons. The pin is checked in `VerifyConnection` before any protocol byte, so the token is never sent to an unpinned or mismatched agent. With no pin, the error names the fingerprint the agent presented.
   - `--insecure` (agent) and `--agent-insecure` (controller) both warn. Each mismatch has its own error: a TLS controller on a plaintext agent fails the handshake with a hint, and a plaintext controller on a TLS agent fails after a 5 s peek with "probably uses TLS".
   - The agent has a 10 s TLS handshake deadline and then a 10 s hello/auth deadline. Line caps are 64 KB before ready, 16 MB for controller messages after that, and 64 MB for agent messages (results).
   - Constant-time token compare as before. ssh stdio is unchanged.
   - A version mismatch gives `VersionError` on both sides: "protocol mismatch: peer speaks agent protocol v1 (brench 0.1.0), this brench speaks v2: install the same brench version…". The agent sends it to the controller as an `error` message.
4. **Docs**:
   - `docs/distributed.md` has a TLS section, a threat model table with what is not covered, flags, a live dashboard section, protocol v2 and the test recipe.
   - Also updated: `docs/guide/distributed.md`, `docs/guide/cli.md`, README, `examples/README.md`, ROADMAP, HANDOFF and CHANGELOG.

## Evidence

- `gofmt -l .` is clean. `go vet ./...` is clean. `GOOS=linux go vet` (dist/cli/tui) and `GOOS=darwin go build ./...` pass.
- `go test ./... -count=1`: everything passes except `TestVsRealDetectsSlowerTarget` (compare, untouched, already listed as load-sensitive). It passes alone (`ok 12.8s`).
- New tests:
  - **dist:** `TestTLSAgentWithGoodPinRuns`, `TestTLSAgentWrongPinFailsBeforeTheToken`, `TestTLSControllerAgainstPlaintextAgent`, `TestPlaintextControllerAgainstTLSAgent`, `TestListenNeedsCertOrInsecure`, `TestAgentHandshakeTimeoutAndPreAuthLimit`, `TestProtocolVersionMismatch` (both directions), `TestFingerprintsAndPinnedSpecs`, `TestLoadOrCreateCertKeepsTheFingerprint`, `TestLiveMergesAgentHistograms`.
  - **loadtest:** `TestEncodeSinceAddsUpToTheWhole`.
  - **tui:** golden `run-dist-{60,80,120}` and `run-connecting-*` (plain and color), plus `TestRenderRunAgents`.
  - **cli:** `TestDistRunWritesShareDirLikeASingleRun` checks the file list against a single run and that no agent port or fingerprint appears in the share files, JSON or MD. `TestDistRunWrongPinFailsClearly` covers exit 3, the mismatch text and the unpinned hint. `TestDistRunLiveDashboard` runs two TLS agents in a TTY-faked app.
- **Real binaries:** `scripts/target` on 127.0.0.1:18313 and two TLS agents on 18314/18315 (one with a persisted cert).
  - `--rate 1000 -d 5s /sleep?ms=2`, pinned: exit 0, 2,500 + 2,500 requests, 1,000.0 req/s. `--share-dir` wrote 6 files and `--json` was written. Zero occurrences of the agent ports in either.
  - Wrong pin: exit 3 with "fingerprint mismatch … the token was not sent".
  - `--agent-insecure` against a TLS agent: exit 3 after 5.6 s with "probably uses TLS". Before the fix it was 10 s and a bare EOF.
  - All three processes were killed by PID. Nothing listens on 18300–18319.
- Ports used by tests: dist 18300–18307, 18316, 18319; cli 18308–18312, 18318. The existing tests moved off 18150–18159.

## Leftovers / notes

- **No interactive TTY check** of the dist dashboard. It was only tested with a fake TTY writer and golden frames, the same limitation as s3-tui.
- **Per-second percentiles** are still the worst agent's value, in the report and live. Making them exact needs per-window encoded histograms from agents. The increment machinery is the natural base for that.
- **Progress size:** every message carries only the increment. That is about a few KB/s per agent for typical runs. Not measured for very wide latency spreads.
- **Protocol v2 is not backward compatible with v1.** It is refused clearly. Controller and agents must run the same version.
- **Not updated:** `site/docs/*.html` (it already lags `docs/guide/`) and `.agents/board.md` (orchestrator-owned). The Sprint 3 remaining line "Distributed runs: no dashboard, no `--share-dir`, TCP agents unencrypted" can be ticked by the orchestrator.
- **No `-race`** (no gcc). The controller's live state is under one mutex and handshake results are written under it. This deserves a `-race` run on the Mac or in CI.
- **Files outside the dist workstream:**
  - `internal/loadtest/export_dist.go` (new file) and the test appended to `export_test.go`.
  - `internal/tui/run.go`: the Agents field, the agents section hook, two badges and the footer.
  - `HANDOFF.md`, `CHANGELOG.md`, `README.md` and `examples/README.md`, which are docs lines only.
