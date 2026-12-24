#!/usr/bin/env bash
# Run step of the brench GitHub Action (action.yml). Testable outside Actions:
# set the env below and point GITHUB_OUTPUT / GITHUB_STEP_SUMMARY at files.
#
# Env: BRENCH (path to the binary), MODE (save | gate), BENCH_ARGS (run flags,
#      split on whitespace: no quotes; use -f config.yaml for headers/bodies),
#      RUNS, ROUNDS (empty: brench's default), METRICS, BASELINE_TARGET, MAX_REGRESSION (empty: brench's default,
#      10% interleaved / 25% sequential), MAX_NOISE, MAX_ERROR_INCREASE, ALPHA,
#      BASELINE_FILE, OUT_DIR, REF, GITHUB_OUTPUT, GITHUB_STEP_SUMMARY.
# Exit: 0 ok or regression (the decision is in the "exit-code" output; the
#       action fails later so the comment is still posted), 2/3 brench errors.
set -uo pipefail

: "${BRENCH:?}" "${MODE:?}" "${BENCH_ARGS:?}" "${BASELINE_FILE:?}" "${OUT_DIR:?}"
GITHUB_OUTPUT="${GITHUB_OUTPUT:-/dev/null}"
GITHUB_STEP_SUMMARY="${GITHUB_STEP_SUMMARY:-/dev/null}"
mkdir -p "$OUT_DIR" "$(dirname "$BASELINE_FILE")"

read -r -a args <<<"$BENCH_ARGS"
common=(--runs "${RUNS:-5}" --quiet)
judge=(--max-error-increase "${MAX_ERROR_INCREASE:-1}" --alpha "${ALPHA:-0.05}")
[ -n "${MAX_REGRESSION:-}" ] && judge+=(--max-regression "$MAX_REGRESSION")
[ -n "${MAX_NOISE:-}" ] && judge+=(--max-noise "$MAX_NOISE")
[ -n "${METRICS:-}" ] && judge+=(--metrics "$METRICS")
rounds=()
[ -n "${ROUNDS:-}" ] && rounds=(--rounds "$ROUNDS")

# report writes the outputs of a gate that ran (gate or interleaved mode).
report() {
  local code=$1 regressed=false noisy=false status=""
  [ "$code" -eq 1 ] && regressed=true
  if [ -f "$OUT_DIR/gate.json" ]; then
    grep -q '"noisy": true' "$OUT_DIR/gate.json" && noisy=true
    status=$(sed -n 's/^  "status": "\([a-z]*\)",*$/\1/p' "$OUT_DIR/gate.json" | head -n 1)
  fi
  [ -f "$OUT_DIR/gate.md" ] && cat "$OUT_DIR/gate.md" >>"$GITHUB_STEP_SUMMARY"
  {
    echo "exit-code=$code"
    echo "regressed=$regressed"
    echo "noisy=$noisy"
    echo "status=$status"
    echo "report-md=$OUT_DIR/gate.md"
    echo "report-json=$OUT_DIR/gate.json"
  } >>"$GITHUB_OUTPUT"
  if [ "$code" -gt 1 ]; then
    echo "::error title=brench gate::brench exited with $code (usage error or failed run); see the log above"
    exit "$code"
  fi
  exit 0
}

case "$MODE" in
interleaved)
  : "${BASELINE_TARGET:?interleaved mode needs BASELINE_TARGET}"
  "$BRENCH" gate --baseline-target "$BASELINE_TARGET" "${rounds[@]}" --quiet "${judge[@]}" \
    --md "$OUT_DIR/gate.md" --json "$OUT_DIR/gate.json" "${args[@]}"
  report $?
  ;;
save)
  "$BRENCH" gate --save-baseline "$BASELINE_FILE" --ref "${REF:-}" "${common[@]}" "${args[@]}"
  code=$?
  if [ "$code" -eq 0 ]; then
    echo "saved=true" >>"$GITHUB_OUTPUT"
    {
      echo "### brench gate: baseline saved"
      echo
      echo "Saved ${RUNS:-5} runs of \`${BENCH_ARGS}\` as the baseline for pull requests."
    } >>"$GITHUB_STEP_SUMMARY"
  fi
  echo "exit-code=$code" >>"$GITHUB_OUTPUT"
  echo "regressed=false" >>"$GITHUB_OUTPUT"
  exit "$code"
  ;;
gate)
  if [ ! -s "$BASELINE_FILE" ]; then
    msg="No baseline found yet: run this workflow on the default branch first (push to it) so a baseline is cached. Skipping the gate."
    echo "::notice title=brench gate::$msg"
    printf '<!-- brench-gate -->\n## brench gate: no baseline\n\n%s\n' "$msg" >"$OUT_DIR/gate.md"
    cat "$OUT_DIR/gate.md" >>"$GITHUB_STEP_SUMMARY"
    {
      echo "exit-code=0"
      echo "regressed=false"
      echo "report-md=$OUT_DIR/gate.md"
    } >>"$GITHUB_OUTPUT"
    exit 0
  fi
  "$BRENCH" gate --baseline "$BASELINE_FILE" "${judge[@]}" \
    --md "$OUT_DIR/gate.md" --json "$OUT_DIR/gate.json" "${common[@]}" "${args[@]}"
  report $?
  ;;
*)
  echo "::error::MODE must be interleaved, save or gate, got '$MODE'"
  exit 2
  ;;
esac
