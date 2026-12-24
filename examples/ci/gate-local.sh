#!/usr/bin/env bash
# The CI gate, on your laptop. Saves a baseline from 5 runs of the "main" build
# (a 5 ms route), then gates two "pull requests": one that changed nothing
# (expect exit 0) and one that made the route 4x slower (expect exit 1).
#
#   bash examples/ci/gate-local.sh      # from the repo root, about 1.5 minutes
#
# In GitHub Actions the composite action in action.yml does the same with a
# cached baseline; see examples/ci/perf.yml and docs/ci.md.
set -uo pipefail

PORT=${PORT:-18093}
RUNS=${RUNS:-5}
OUT=${OUT:-gate-out}
mkdir -p "$OUT"
tmp=$(mktemp -d)
wait_for() { for _ in $(seq 1 100); do curl -s -o /dev/null "http://127.0.0.1:$1/" && return 0; sleep 0.1; done; echo "nothing listening on port $1" >&2; exit 3; }
ext=""; [[ "$(go env GOOS)" == windows ]] && ext=.exe

go build -o "$tmp/target$ext" ./scripts/target || exit 3
BRENCH=${BRENCH:-}
if [[ -z "$BRENCH" ]]; then go build -o "$tmp/brench$ext" . && BRENCH="$tmp/brench$ext"; fi

"$tmp/target$ext" -addr "127.0.0.1:$PORT" & pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT
wait_for "$PORT"

load=(--rate 100 -d 4s --warmup 1s --allow-private -q)

echo "== main: save a baseline ($RUNS runs)"
"$BRENCH" gate --save-baseline "$OUT/base.json" --runs "$RUNS" --ref main \
  "http://127.0.0.1:$PORT/sleep?ms=5" "${load[@]}" || exit 3

echo "== PR 1: no change"
"$BRENCH" gate --baseline "$OUT/base.json" --runs "$RUNS" --md "$OUT/pr1.md" \
  "http://127.0.0.1:$PORT/sleep?ms=5" "${load[@]}"
echo "exit code $? (0 = no regression)"

echo "== PR 2: the route got slower (5 ms -> 20 ms)"
"$BRENCH" gate --baseline "$OUT/base.json" --runs "$RUNS" --md "$OUT/pr2.md" \
  "http://127.0.0.1:$PORT/sleep?ms=20" "${load[@]}"
echo "exit code $? (1 = regression)"

echo "PR comments: $OUT/pr1.md $OUT/pr2.md"
