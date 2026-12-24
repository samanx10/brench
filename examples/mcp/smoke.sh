#!/usr/bin/env bash
# Talk to brench mcp by hand, the way Claude Code does: initialize, list the
# tools, run one short benchmark against the local test server.
# Useful to check the server works before adding it to an agent.
#
#   bash examples/mcp/smoke.sh        # from the repo root, about 10 seconds
#
# To add brench to Claude Code for real:
#   claude mcp add brench -- brench mcp --allow-private
#   claude mcp add --scope project brench -- brench mcp --allow-private   # writes .mcp.json
# examples/mcp/mcp.json is what that project file looks like.
set -euo pipefail

PORT=${PORT:-18094}
tmp=$(mktemp -d)
wait_for() { for _ in $(seq 1 100); do curl -s -o /dev/null "http://127.0.0.1:$1/" && return 0; sleep 0.1; done; echo "nothing listening on port $1" >&2; exit 3; }
ext=""; [[ "$(go env GOOS)" == windows ]] && ext=.exe
BRENCH=${BRENCH:-}
if [[ -z "$BRENCH" ]]; then go build -o "$tmp/brench$ext" . && BRENCH="$tmp/brench$ext"; fi
go build -o "$tmp/target$ext" ./scripts/target
"$tmp/target$ext" -addr "127.0.0.1:$PORT" & pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT
wait_for "$PORT"

# A throwaway history file, so the smoke test does not touch your real one.
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"smoke","version":"0"}}}' \
  '{"jsonrpc":"2.0","method":"notifications/initialized"}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
  "{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"run_benchmark\",\"arguments\":{\"url\":\"http://127.0.0.1:$PORT/sleep?ms=5\",\"requestsPerSecond\":100,\"durationSeconds\":5,\"allowPrivate\":true,\"assertions\":{\"maxP99Ms\":100}}}}" \
  | "$BRENCH" mcp --allow-private --store-path "$tmp/runs.json" > "$tmp/out.jsonl"

echo "tools:"; grep -o '"name":"[a-z_]*"' "$tmp/out.jsonl" | sort -u | sed 's/^/  /'
echo "run_benchmark reply (first 600 bytes):"
tail -n 1 "$tmp/out.jsonl" | head -c 600; echo
