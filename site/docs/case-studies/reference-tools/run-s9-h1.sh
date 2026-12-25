#!/bin/bash
# Sprint 9 addition, measured with the s9/h1 build (direct HTTP/1.1 path
# extended to https and every method), not the sprint8 tree the other s9
# files use. Closed loop, 50 connections, 10 s, brench in both client modes
# interleaved with oha:
#   e-*: HTTPS GET against scripts/target -tls-h1 (HTTP/1.1 only, no h2).
#        `brench run` has no flag to trust a self-signed certificate and Go
#        on macOS ignores SSL_CERT_FILE, so brench runs here through the
#        engine's BenchmarkEngineExternal test binary (BRENCH_BENCH_CA, 50
#        workers, one 10 s run); oha uses --insecure.
#   f-*: plain-http POST of a 13-byte JSON body, `brench run -m POST`.
# Tools on PATH: oha; H1BIN holds brench, target and loadtest.test from s9/h1.
#   H1BIN=~/.brench-s9/h1/bin OUT=raw/s9 ROUNDS=3 bash run-s9-h1.sh
set -u
O=${OUT:-raw/s9}; mkdir -p $O; R=${ROUNDS:-3}; B=$H1BIN
ulimit -n 10240
TIMEFORMAT='cpu user=%U sys=%S wall=%R'
log() { echo "$*" | tee -a $O/log.txt; }
timed() {
  local n=$1; shift
  { time "$@" > $O/$n.out 2> $O/$n.err ; } 2> $O/$n.cpu
  log "$n exit=$? $(cat $O/$n.cpu) load=$(sysctl -n vm.loadavg)"
}
NET="env BRENCH_HTTP_CLIENT=nethttp"
CA=$O/target-ca.pem
$B/target -addr 127.0.0.1:18694 -tls-addr 127.0.0.1:18695 -tls-h1 -tls-cert $CA >/dev/null 2>&1 & tp=$!; sleep 1
P=http://127.0.0.1:18694/; S=https://127.0.0.1:18695/
BODY='{"hello":"x"}'
BT="$B/loadtest.test -test.run=^$ -test.bench=EngineExternal -test.benchtime=1x"
BENV="env BRENCH_BENCH_URL=$S BRENCH_BENCH_CA=$CA BRENCH_BENCH_SECONDS=10"
for r in $(seq $R); do
  timed e-brench-$r $BENV $BT
  timed e-oha-$r oha -c 50 -z 10s --insecure --no-tui --output-format json $S
  timed e-brenchnet-$r $NET $BENV $BT
done
for r in $(seq $R); do
  timed f-brench-$r $B/brench run $P --allow-private -m POST -b "$BODY" -H 'Content-Type: application/json' -c 50 -d 10s --no-live --json $O/f-brench-$r.json
  timed f-oha-$r oha -c 50 -z 10s -m POST -d "$BODY" -T application/json --no-tui --output-format json $P
  timed f-brenchnet-$r $NET $B/brench run $P --allow-private -m POST -b "$BODY" -H 'Content-Type: application/json' -c 50 -d 10s --no-live --json $O/f-brenchnet-$r.json
done
kill $tp; wait $tp 2>/dev/null
rm -f $CA
log DONE-H1
