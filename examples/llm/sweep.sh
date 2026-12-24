#!/usr/bin/env bash
# Find the concurrency where an LLM server stops scaling.
#
# Default: a fake OpenAI-compatible server (scripts/fakellm) that streams 64
# tokens, 200 ms to the first token, 20 ms between tokens, and serves at most
# 4 streams at once (like a GPU with a batch size of 4). brench should report
# that throughput stops scaling after concurrency 4 and TTFT climbs.
#
#   bash examples/llm/sweep.sh                         # fakellm, about 1 minute
#   OLLAMA_MODEL=llama3.2 bash examples/llm/sweep.sh   # your local Ollama instead
#
# Ollama must be running (ollama serve) with the model pulled. Hosted APIs:
#   brench llm --base-url https://api.openai.com/v1 --model gpt-4o-mini \
#     --api-key-env OPENAI_API_KEY -c 1,4 -d 20s
# (--api-key-env takes the NAME of the variable; the key is never stored.)
set -euo pipefail

PORT=${PORT:-18130}
OUT=${OUT:-llm-out}
LEVELS=${LEVELS:-1,2,4,8,16}
mkdir -p "$OUT"
tmp=$(mktemp -d)
wait_for() { for _ in $(seq 1 100); do curl -s -o /dev/null "http://127.0.0.1:$1/" && return 0; sleep 0.1; done; echo "nothing listening on port $1" >&2; exit 3; }
ext=""; [[ "$(go env GOOS)" == windows ]] && ext=.exe
BRENCH=${BRENCH:-}
if [[ -z "$BRENCH" ]]; then go build -o "$tmp/brench$ext" . && BRENCH="$tmp/brench$ext"; fi

if [[ -n "${OLLAMA_MODEL:-}" ]]; then
  "$BRENCH" llm --base-url http://127.0.0.1:11434/v1 --model "$OLLAMA_MODEL" --allow-private \
    -c "${LEVELS}" -n 20 --max-tokens 128 --json "$OUT/llm.json" --share-dir "$OUT/share"
  exit
fi

go build -o "$tmp/fakellm$ext" ./scripts/fakellm
"$tmp/fakellm$ext" --addr "127.0.0.1:$PORT" --ttft 200ms --itl 20ms --tokens 64 --slots 4 & pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT
wait_for "$PORT"

"$BRENCH" llm --base-url "http://127.0.0.1:$PORT/v1" --model fake --allow-private \
  -c "$LEVELS" -d 10s --json "$OUT/llm.json" --share-dir "$OUT/share"
