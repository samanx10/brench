#!/usr/bin/env bash
# Command step of the brench GitHub Action (action.yml): run any brench
# command (run, vs, gate, ws, grpc, curl) with the action's outputs added.
# brench itself appends its Markdown summary to $GITHUB_STEP_SUMMARY, writes
# p50_ms, p99_ms, rps, error_rate, slo_pass, ... to $GITHUB_OUTPUT and prints
# annotations. Testable outside Actions: set the env below and point
# GITHUB_OUTPUT / GITHUB_STEP_SUMMARY at files.
#
# Env: BRENCH (path to the binary), ARGS (the brench command line, split on
#      whitespace: no quotes; a URL or a flag first means `run`), CONFIG
#      (config file: adds -f, and alone means `run -f CONFIG`), SLO (adds
#      --slo; run, ws and grpc only), HISTORY (adds --history FILE to run,
#      ws, grpc and curl and appends the trend to the summary), OUT_DIR
#      (reports go here),
#      GITHUB_OUTPUT, GITHUB_STEP_SUMMARY.
# Outputs: exit-code, command, out-dir, report-md, report-json, report-html.
# Exit: 0 whatever brench returned (the action fails in a later step, so the
#       artifact and the PR comment are still written); 2 for bad inputs.
set -uo pipefail

: "${BRENCH:?}" "${OUT_DIR:?}"
GITHUB_OUTPUT="${GITHUB_OUTPUT:-/dev/null}"
GITHUB_STEP_SUMMARY="${GITHUB_STEP_SUMMARY:-/dev/null}"
mkdir -p "$OUT_DIR"

args=()
[ -n "${ARGS:-}" ] && read -r -a args <<<"$ARGS"
if [ "${#args[@]}" -eq 0 ]; then
  if [ -z "${CONFIG:-}" ]; then
    echo "::error title=brench::give the args input (for example: run http://127.0.0.1:8080/ -d 10s) or a config file"
    echo "exit-code=2" >>"$GITHUB_OUTPUT"
    exit 2
  fi
  args=(run)
fi

sub="${args[0]}"
rest=(${args[@]+"${args[@]:1}"})
case "$sub" in
run | vs | gate | ws | websocket | grpc | curl) ;;
brench)
  echo "::error title=brench::leave out the word brench: args: ${ARGS#brench }"
  echo "exit-code=2" >>"$GITHUB_OUTPUT"
  exit 2
  ;;
*)
  sub=run
  rest=("${args[@]}")
  ;;
esac

extra=()
[ -n "${CONFIG:-}" ] && extra+=(-f "$CONFIG")
if [ -n "${SLO:-}" ]; then
  case "$sub" in
  run | ws | websocket | grpc | curl) extra+=(--slo "$SLO") ;;
  *)
    echo "::error title=brench::the slo input works with run, ws, grpc and curl, not $sub (use brench gate options for $sub)"
    echo "exit-code=2" >>"$GITHUB_OUTPUT"
    exit 2
    ;;
  esac
fi
if [ -n "${HISTORY:-}" ]; then
  case "$sub" in
  run | ws | websocket | grpc | curl) extra+=(--history "$HISTORY") ;;
  *)
    echo "::error title=brench::the history input works with run, ws, grpc and curl, not $sub"
    echo "exit-code=2" >>"$GITHUB_OUTPUT"
    exit 2
    ;;
  esac
fi
md="$OUT_DIR/summary.md" json="$OUT_DIR/result.json" html=""
case "$sub" in
run | ws | websocket | grpc | curl)
  html="$OUT_DIR/report.html"
  extra+=(--json "$json" --md "$md" --html "$html")
  ;;
vs) extra+=(--json "$json" --md "$md") ;;
gate) extra+=(--json "$json" --md "$md") ;;
esac

# (${a[@]+"${a[@]}"} keeps empty arrays safe under set -u on bash 3.2, macOS.)
# Flags go right after the subcommand: brench curl takes the curl command
# after --, and every other command accepts flags before its URLs.
cmd=("$sub" ${extra[@]+"${extra[@]}"} ${rest[@]+"${rest[@]}"})
echo "brench ${cmd[*]}"
before=$(wc -c <"$GITHUB_STEP_SUMMARY" 2>/dev/null || echo 0)
"$BRENCH" "${cmd[@]}"
code=$?
after=$(wc -c <"$GITHUB_STEP_SUMMARY" 2>/dev/null || echo 0)
# A brench release older than the CI output does not write the summary itself.
if [ "$before" = "$after" ] && [ -s "$md" ] && [ "$GITHUB_STEP_SUMMARY" != /dev/null ]; then
  cat "$md" >>"$GITHUB_STEP_SUMMARY"
fi
# With a history, the trend of the target this step just ran goes under the
# summary: --latest picks the newest completed run's target (the run above,
# unless it failed; then nothing is added).
if [ -n "${HISTORY:-}" ] && [ -s "$HISTORY" ] && [ "$GITHUB_STEP_SUMMARY" != /dev/null ] && [ "$code" -le 1 ]; then
  "$BRENCH" history trend --history "$HISTORY" --latest -o md >>"$GITHUB_STEP_SUMMARY" 2>/dev/null || true
fi
{
  echo "exit-code=$code"
  echo "command=brench ${cmd[*]}"
  echo "out-dir=$OUT_DIR"
  [ -s "$md" ] && echo "report-md=$md"
  [ -s "$json" ] && echo "report-json=$json"
  [ -n "$html" ] && [ -s "$html" ] && echo "report-html=$html"
} >>"$GITHUB_OUTPUT"
case "$code" in
0) ;;
1) echo "brench exited 1: an SLO, assertion, baseline or gate check failed (see the job summary)" ;;
2) echo "::error title=brench::brench exited 2: a usage or config error; see the log above" ;;
*) echo "::error title=brench::brench exited $code: the run failed; see the log above" ;;
esac
exit 0
