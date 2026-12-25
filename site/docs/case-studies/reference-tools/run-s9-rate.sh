#!/bin/bash
# Sprint 9 addition: CPU at the same fixed rate. A closed loop lets every tool
# use as many cores as it can, so CPU per request there partly measures how
# hard a tool spins. Here every tool sends 10,000 req/s (brench's default
# --rate cap) for 10 s against the
# plain target, and the CPU per 100k requests compares like with like.
# Same conventions as run-s9.sh.
#   OUT=raw/s9 ROUNDS=3 bash run-s9-rate.sh
set -u
O=${OUT:-raw/s9}; mkdir -p $O; R=${ROUNDS:-3}
REF=$(cd "$(dirname "$0")" && pwd)
ulimit -n 10240
TIMEFORMAT='cpu user=%U sys=%S wall=%R'
log() { echo "$*" | tee -a $O/log.txt; }
timed() {
  local n=$1; shift
  { time "$@" > $O/$n.out 2> $O/$n.err ; } 2> $O/$n.cpu
  log "$n exit=$? $(cat $O/$n.cpu) load=$(sysctl -n vm.loadavg)"
}
NET="env BRENCH_HTTP_CLIENT=nethttp"
TMP=$O/tmp; mkdir -p $TMP
target -addr 127.0.0.1:18693 >/dev/null 2>&1 & tp=$!; sleep 1
U=http://127.0.0.1:18693/
echo "GET $U" > $TMP/t.txt
for r in $(seq $R); do
  timed d-brench-$r brench run $U --allow-private --rate 10000 -d 10s --no-live --json $O/d-brench-$r.json
  timed d-oha-$r oha -q 10000 -c 50 -z 10s --no-tui --output-format json $U
  timed d-brenchnet-$r $NET brench run $U --allow-private --rate 10000 -d 10s --no-live --json $O/d-brenchnet-$r.json
  timed d-oha-corr-$r oha -q 10000 -c 50 -z 10s --latency-correction --no-tui --output-format json $U
  timed d-vegeta-$r sh -c "vegeta attack -targets=$TMP/t.txt -rate=10000 -duration=10s > $TMP/v.bin; vegeta report -type=json $TMP/v.bin"
  timed d-k6-$r k6 run -q -e URL=$U -e RATE=10000 -e DUR=10s --summary-export $O/d-k6-$r.json $REF/k6-rate.js
done
kill $tp; wait $tp 2>/dev/null
rm -rf $TMP
log DONE-RATE
