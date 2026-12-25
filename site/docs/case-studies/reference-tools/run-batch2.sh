#!/bin/bash
# Second batch, after wrk2's arm64 getopt fix (build-wrk2.sh): the closed-loop
# comparison again with all five tools and 5 rounds, and wrk2's two runs of
# the stall test. Same pinning and conventions as run.sh.
#   docker run --rm -v "$PWD/raw/batch2:/out" -v "$PWD:/ref:ro" brench-ref /ref/run-batch2.sh
set -u
O=/out; mkdir -p $O
T="taskset -c 4-9"
TIMEFORMAT='cpu user=%U sys=%S wall=%R'
log() { echo "$*" | tee -a $O/log.txt; }
timed() {
  local n=$1; shift
  { time "$@" > $O/$n.out 2> $O/$n.err ; } 2> $O/$n.cpu
  log "$n exit=$? $(cat $O/$n.cpu)"
}
{ echo "nproc=$(nproc) $(uname -srm)"; oha --version; k6 version; vegeta -version | head -1; ghz --version; wrk2 -v 2>&1 | head -1; brench version; } > $O/versions.txt 2>&1

taskset -c 0-3 target -addr 127.0.0.1:18673 >/dev/null 2>&1 & tp=$!; sleep 1
U=http://127.0.0.1:18673/
echo "GET $U" > /tmp/t.txt
for r in 1 2 3 4 5; do
  timed a-brench-$r $T brench run $U --allow-private -c 50 -d 10s --no-live --json $O/a-brench-$r.json
  timed a-oha-$r $T oha -c 50 -z 10s --no-tui --output-format json $U
  timed a-vegeta-$r sh -c "$T vegeta attack -targets=/tmp/t.txt -rate=0 -workers=50 -max-workers=50 -duration=10s > /tmp/v.bin; vegeta report -type=json /tmp/v.bin"
  timed a-k6-$r $T k6 run -q --vus 50 --duration 10s -e URL=$U --summary-export $O/a-k6-$r.json /ref/k6-closed.js
  timed a-wrk2-$r $T wrk2 -t6 -c50 -d10s -R1000000 --latency $U
done
kill $tp; wait $tp 2>/dev/null

taskset -c 0-3 target -addr 127.0.0.1:18674 >/dev/null 2>&1 & tp=$!; sleep 1
S="http://127.0.0.1:18674/stall?every=2&for=500"
for r in 1 2; do
  timed b-wrk2-c50-$r $T wrk2 -t4 -c50 -d20s -R2000 --latency "$S"
  timed b-wrk2-c1000-$r $T wrk2 -t4 -c1000 -d20s -R2000 --latency "$S"
done
kill $tp; wait $tp 2>/dev/null
log DONE
