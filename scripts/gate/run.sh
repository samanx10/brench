#!/usr/bin/env bash
# Run step of the brench GitHub Action (action.yml). Testable outside Actions:
# set the env below and point GITHUB_OUTPUT / GITHUB_STEP_SUMMARY at files.
#
# Env: BRENCH (path to the binary), MODE (save | gate), BENCH_ARGS (run flags,
#      split on whitespace: no quotes; use -f config.yaml for headers/bodies),
#      RUNS, MAX_REGRESSION, MAX_ERROR_INCREASE, ALPHA, BASELINE_FILE,
#      OUT_DIR, REF, GITHUB_OUTPUT, GITHUB_STEP_SUMMARY.
# Exit: 0 ok or regression (the decision is in the "exit-code" output; the
#       action fails later so the comment is still posted), 2/3 brench errors.
set -uo pipefail

: "${BRENCH:?}" "${MODE:?}" "${BENCH_ARGS:?}" "${BASELINE_FILE:?}" "${OUT_DIR:?}"
GITHUB_OUTPUT="${GITHUB_OUTPUT:-/dev/null}"
GITHUB_STEP_SUMMARY="${GITHUB_STEP_SUMMARY:-/dev/null}"
mkdir -p "$OUT_DIR" "$(dirname "$BASELINE_FILE")"

read -r -a args <<<"$BENCH_ARGS"
common=(--runs "${RUNS:-5}" --quiet)

case "$MODE" in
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
  "$BRENCH" gate --baseline "$BASELINE_FILE" \
    --max-regression "${MAX_REGRESSION:-0.10}" --max-error-increase "${MAX_ERROR_INCREASE:-1}" --alpha "${ALPHA:-0.05}" \
    --md "$OUT_DIR/gate.md" --json "$OUT_DIR/gate.json" "${common[@]}" "${args[@]}"
  code=$?
  regressed=false
  [ "$code" -eq 1 ] && regressed=true
  [ -f "$OUT_DIR/gate.md" ] && cat "$OUT_DIR/gate.md" >>"$GITHUB_STEP_SUMMARY"
  {
    echo "exit-code=$code"
    echo "regressed=$regressed"
    echo "report-md=$OUT_DIR/gate.md"
    echo "report-json=$OUT_DIR/gate.json"
  } >>"$GITHUB_OUTPUT"
  if [ "$code" -gt 1 ]; then
    echo "::error title=brench gate::brench exited with $code (usage error or failed run); see the log above"
    exit "$code"
  fi
  exit 0
  ;;
*)
  echo "::error::MODE must be save or gate, got '$MODE'"
  exit 2
  ;;
esac
