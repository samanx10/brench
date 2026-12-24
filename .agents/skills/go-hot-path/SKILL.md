---
name: go-hot-path
description: Rules for Go code that runs once per request in brench (workers, executors, metrics recording, httptrace hooks). Use when editing internal/loadtest.
---

# Go hot path

The generator must never be the bottleneck. At 150k req/s you have about 6 µs of budget per request across all cores.

## Rules

- **No global mutex per request.** Record into per-worker (or sharded by worker index) histograms and counters, merge on snapshot. Atomics are fine for a few shared counters; a contended `sync.Mutex` is not.
- **No per-request allocations you can avoid.** Reuse body readers (`bytes.NewReader` on a shared `[]byte` is fine), pre-build header maps once, avoid `fmt.Sprintf` and `map` lookups keyed by strings in the loop. Status codes go into a fixed array (`[600]int64`) per shard, errors into a small map only on the error path.
- **Snapshots are cheap and rare** (every 500 ms to 1 s): they may lock and merge, but they must not stop workers for long. Swap or copy shard histograms, never sort millions of samples.
- **Time**: use `time.Now()` once per event and monotonic differences. For constant-rate, compute each slot from the run start (`start.Add(k * interval)`), never by accumulating sleeps.
- **Scheduling**: one dispatcher goroutine owns the schedule and hands slots to a bounded pool of senders through a buffered channel. If no sender is free when a slot is due, count a dropped iteration; don't block the dispatcher or spawn unbounded goroutines.
- **Bodies**: always drain (bounded) and close response bodies so connections are reused. Read the body fully only when an extractor needs it.
- **httptrace**: attach a `ClientTrace` per request; keep the callbacks writing into a small struct on the stack of the request, not into shared state.
- **Context**: every loop selects on `ctx.Done()`; cancellation must stop the run within one request timeout.
- **Lifecycle**: duration expiry → `completed`; user stop → `cancelled`; setup failure → `failed`. Keep this in one place.

## Prove it

- `go test -race ./internal/loadtest/...` must pass.
- Add a `BenchmarkRecord` (and similar) and report ns/op and allocs/op before and after.
- Run the reference comparison in `.agents/skills/verify-brench/SKILL.md`: brench closed mode must stay within ~25% of `oha` throughput on the same target, and constant-rate must hold its target rate within 1%.
