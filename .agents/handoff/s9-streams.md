# Sprint 9 handoff: streams

Branch `s9/streams` from `sprint8`. Windows 11, Go 1.27.5. Local commits only: not pushed, no AI trailers. Ports used: 18920 (grpctarget), 18921/18922 (two `--insecure` TCP agents), 18923 (`brench serve`). All four were stopped by PID.

## Landed

| Commit | What |
|---|---|
| 91a6b0a | `Progress.Stream` (`*loadtest.PartialStream`, cumulative, optional within protocol v2): agents send their stream totals with each progress message. `liveState` keeps the latest one. `mergeLive` adds them with `loadtest.MergeStreamStats` (the same `addStreams` that `mergeStreams` uses for the final partials) into `dist.Live.Stream`. msg/s uses the longest measured elapsed time. `distFrame` passes `Stream`, its words and a `msgRate` meter, so the TUI draws the same stream rows as a single-process run. The agent table header uses the protocol's rate (`calls/s`, or `rate` when the unit is too long) instead of `req/s`. New `Engine.LiveStream()`. Tests: `TestDistLiveMergesStreams` (two agents: rows appear mid-run, and the last live view equals the final totals), `TestProgressStreamIsOptional` (old-agent progress gives no rows, a newer field is ignored by an old decoder, the last totals are kept), `TestDistFrameShowsStreamRows`. |
| fc852a9 | Markdown: the table header is `w.Title()` and throughput uses `w.Rate`. The failed/dropped notes, omission block, verdict and closed-loop note go through `w.Say`. The bidi stream line says "N round trips". `protocolNote` names the record ("Each call is…", "Each round trip is…", "Each message is…"). It is used by Markdown and the terminal report. JUnit already used `quietLine`, which speaks the protocol; a test now covers it. `TestMarkdownAndJUnitSpeakTheProtocol`; `TestWSCommand` assertion updated on purpose. |
| d20c846 | Sub-ms formatter: `fmtMs` (util.js) and `rptSubMs` (HTML report) keep 3 significant figures but drop padding zeros past the 3rd decimal (1 µs). So 0.003 instead of 0.00300; 0.0371, 0.040 and 0.500 are unchanged. No goldens held the old form. `TestRptFmtSubMillisecond` extended; `TestWebFmtMsMatchesReport` (node) checks that JS and Go give the same output. |
| c0ac2c5 | `compactJSON` (proto.js) removes the whitespace between JSON tokens without re-parsing numbers, so int64 digits are kept. Text that is not JSON is unchanged. The gRPC `--data` is compacted before `shq`. The WebSocket message and HTTP body are NOT compacted, because their bytes matter. `TestWebGRPCCliCompactsData` reads the quoted argument back through `sh`. |
| 7383356 | The distributed progress line and per-agent lines (`share N workers, R <rate>`, `N <records>`) use protowords. The controller's progress sum carries the call kind. The `TestDistGRPCWithProtoSendsDescriptorsInline` assertion was extended. |
| d99c171 | Found in the browser: before `targetRps` arrived, a hand-typed bidi method showed the pill "gRPC unary". Live snapshots now carry `grpcKind` (new `Engine.GRPCKind()`). Until it arrives the pill says "gRPC"; `adoptKind` then names the kind and its words, and a bidi stream rate still switches through `adoptTarget`. `TestLiveSnapshotCarriesResolvedTarget` now also asserts `grpcKind`. |
| 9ab724f | Found in the browser: at 375 px, "100.0 round trips/s" ran past the edge of its half-width tile. The unit is now an inline-block that drops under the number. Checked that tiles at 1440 px stay on one line. |
| 29b4b1e | docs/distributed.md: the live dashboard has stream rows, and agents from before this change show none. Site regenerated (44 pages, `-check` ok). |

## Protocol compatibility

Stream counters are additive, like `WindowLatency`; there is no new capability. Old controllers ignore `snapshot.stream`. Old agents simply send no stream counters, so their runs show no rows. Gating was not needed, because nothing is refused: `proto1` already gates ws/grpc configs on agents.

## Verification

- `gofmt` clean, `go vet ./...` clean, `go test ./... -count=1`: all packages ok (one full run at the end).
- Real binaries, two TCP agents:
  - `grpc ... Target/Stream -c 4 -d 8s --live --agents …` under `scripts/ttycheck` at 120 cols. The dashboard redraws in place with no wrapping. The stream rows show (`streams 717 · messages 2,151 received · msg/s 959.9`, first msg and gap p50/p99/p99.9), and the agent header reads `calls/s`. ttycheck's "report" check fails only because a gRPC report has no "Responses" section; that was already the case before this branch.
  - bidi `--stream-rate 10 -c 4`: agent lines read `share 2 workers, 20 round trips/s … 60 round trips`. HTTP runs still say req/s and requests.
  - bidi `--md`: `| Round trips | Throughput |`, `40.0 round trips/s`, "Each round trip is…". JUnit system-out says round trips.
- Browser (Playwright, `brench serve` + grpctarget):
  - Hand-typed `brench.target.Target/Chat`, Concurrency 5, stream rate 20. The CLI line is `--data '{"message":"it'\''s a test"}'` on one line.
  - Live view: the pill reads "gRPC" for about 300 ms, then the snapshot switches it to "gRPC bidi-streaming · Fixed rate" with Completed `100 round trips/s · target 100`.
  - 0 console errors; no horizontal overflow at 1440 or 375.
  - Screenshots are in `C:\Users\Admin\AppData\Local\Temp\claude\s\191997941827\scratchpad\s9-streams\`: form-1440.png, live-bidi-1440.png, live-bidi-375.png (before the tile fix), live-bidi-375-fixed.png, report-bidi-375.png, report-bidi-1440.png.

## Left / notes

- The web UI has no distributed runs (serve never uses agents), so there are no agent stream rows to check there.
- Before the kind is known, the live view's throughput unit for a hand-typed streaming method is `calls/s`, and the first distributed progress line (sent before any agent has reported) says `calls`. Both correct themselves once the kind arrives.
- Wording left as is: the engine's omission verdict sentence mixes "1.54 ms" and "(629 µs)" (`loadtest.fmtDur`), and it still says "slow responses" for ws/grpc (`Say` only rewrites "a response"/"its response").
- Files outside the streams scope: `internal/loadtest/proto_stream.go` (`LiveStream`, `MergeStreamStats`, `GRPCKind`), `internal/server/websocket.go`, `internal/server/report.go` (`rptSubMs`), `internal/tui/agents.go`, `web/js/{util,proto,live}.js`, `web/style.css`, `docs/distributed.md`.
- CHANGELOG lines are the commit subjects above. CHANGELOG, HANDOFF, ROADMAP and the board were not touched.
