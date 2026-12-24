#!/usr/bin/env bash
# Is v2 actually slower than v1? Two copies of the test server stand in for two
# builds of your service: v1 answers in 10 ms, v2 in 11 ms (10% slower).
# brench vs runs them in interleaved rounds and says whether the difference is
# real, with a confidence interval and a p-value.
#
#   bash examples/vs/two-versions.sh             # from the repo root
#   ROUNDS=12 bash examples/vs/two-versions.sh   # more rounds, tighter verdict
#
# With your own service: start v1 and v2 on two ports and run only the
# "brench vs" line with your URLs.
set -euo pipefail

PORT_A=${PORT_A:-18091}
PORT_B=${PORT_B:-18092}
ROUNDS=${ROUNDS:-6}
OUT=${OUT:-vs-out}
mkdir -p "$OUT"
tmp=$(mktemp -d)
wait_for() { for _ in $(seq 1 100); do curl -s -o /dev/null "http://127.0.0.1:$1/" && return 0; sleep 0.1; done; echo "nothing listening on port $1" >&2; exit 3; }
ext=""; [[ "$(go env GOOS)" == windows ]] && ext=.exe

go build -o "$tmp/target$ext" ./scripts/target
BRENCH=${BRENCH:-}
if [[ -z "$BRENCH" ]]; then go build -o "$tmp/brench$ext" . && BRENCH="$tmp/brench$ext"; fi

"$tmp/target$ext" -addr "127.0.0.1:$PORT_A" & pa=$!
"$tmp/target$ext" -addr "127.0.0.1:$PORT_B" & pb=$!
trap 'kill $pa $pb 2>/dev/null || true' EXIT
wait_for "$PORT_A"
wait_for "$PORT_B"

"$BRENCH" vs "http://127.0.0.1:$PORT_A/sleep?ms=10" "http://127.0.0.1:$PORT_B/sleep?ms=11" \
  --allow-private --label-a v1 --label-b v2 \
  --rate 200 --round 5s --rounds "$ROUNDS" --warmup 2s \
  --json "$OUT/vs.json" --share-dir "$OUT/share"

echo "poster: $OUT/share/poster.svg  card: $OUT/share/og.svg  summary: $OUT/share/summary.md"
