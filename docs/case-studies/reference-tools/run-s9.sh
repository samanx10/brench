#!/bin/bash
# Sprint 9 re-measure: run.sh's three comparisons, natively on macOS (no
# Docker, no CPU pinning: macOS has no taskset), with brench's own HTTP/1.1
# client (default, "brench") and with BRENCH_HTTP_CLIENT=nethttp
# ("brenchnet") interleaved with the other tools. wrk (closed loop) stands in
# for wrk2, which was not built for this batch. Tools on PATH:
#   brench target grpctarget oha wrk k6 vegeta ghz
#   OUT=raw/s9 ROUNDS=5 bash run-s9.sh
set -u
O=${OUT:-raw/s9}; mkdir -p $O; R=${ROUNDS:-5}; RS=${STALL_ROUNDS:-3}
REF=$(cd "$(dirname "$0")" && pwd)
ulimit -n 10240
TIMEFORMAT='cpu user=%U sys=%S wall=%R'
log() { echo "$*" | tee -a $O/log.txt; }
timed() { # name cmd... : stdout to $O/name.out, cpu line to $O/name.cpu
  local n=$1; shift
  { time "$@" > $O/$n.out 2> $O/$n.err ; } 2> $O/$n.cpu
  log "$n exit=$? $(cat $O/$n.cpu) load=$(sysctl -n vm.loadavg)"
}
NET="env BRENCH_HTTP_CLIENT=nethttp"
{ echo "$(sysctl -n machdep.cpu.brand_string) ncpu=$(sysctl -n hw.ncpu) $(uname -srm) macOS $(sw_vers -productVersion)"; oha --version; wrk -v 2>&1 | head -1; k6 version; echo "vegeta v12.13.0 (go install)"; echo "ghz v0.121.0 (go install)"; brench version; pmset -g batt | tail -1; } > $O/versions.txt 2>&1
TMP=$O/tmp; mkdir -p $TMP

# (a) closed loop, max throughput, 50 connections, 10 s
target -addr 127.0.0.1:18690 >/dev/null 2>&1 & tp=$!; sleep 1
U=http://127.0.0.1:18690/
echo "GET $U" > $TMP/t.txt
for r in $(seq $R); do
  timed a-brench-$r brench run $U --allow-private -c 50 -d 10s --no-live --json $O/a-brench-$r.json
  timed a-oha-$r oha -c 50 -z 10s --no-tui --output-format json $U
  timed a-brenchnet-$r $NET brench run $U --allow-private -c 50 -d 10s --no-live --json $O/a-brenchnet-$r.json
  timed a-wrk-$r wrk -t6 -c50 -d10s --latency $U
  timed a-vegeta-$r sh -c "vegeta attack -targets=$TMP/t.txt -rate=0 -workers=50 -max-workers=50 -duration=10s > $TMP/v.bin; vegeta report -type=json $TMP/v.bin"
  timed a-k6-$r k6 run -q --vus 50 --duration 10s -e URL=$U --summary-export $O/a-k6-$r.json $REF/k6-closed.js
done
kill $tp; wait $tp 2>/dev/null

# (b) constant rate 2000/s, 20 s, against 500 ms stalls every 2 s
target -addr 127.0.0.1:18691 >/dev/null 2>&1 & tp=$!; sleep 1
S="http://127.0.0.1:18691/stall?every=2&for=500"
echo "GET $S" > $TMP/s.txt
for r in $(seq $RS); do
  timed b-brench-$r brench run "$S" --allow-private --rate 2000 -d 20s --no-live --json $O/b-brench-$r.json
  timed b-oha-c50-$r oha -q 2000 -c 50 -z 20s --no-tui --output-format json "$S"
  timed b-brenchnet-$r $NET brench run "$S" --allow-private --rate 2000 -d 20s --no-live --json $O/b-brenchnet-$r.json
  timed b-oha-c50-corr-$r oha -q 2000 -c 50 -z 20s --latency-correction --no-tui --output-format json "$S"
  timed b-oha-c1000-$r oha -q 2000 -c 1000 -z 20s --no-tui --output-format json "$S"
  timed b-k6-$r k6 run -q -e URL="$S" -e RATE=2000 -e DUR=20s --summary-export $O/b-k6-$r.json $REF/k6-rate.js
  timed b-vegeta-$r sh -c "vegeta attack -targets=$TMP/s.txt -rate=2000 -duration=20s > $TMP/vs.bin; vegeta report -type=json $TMP/vs.bin"
done
kill $tp; wait $tp 2>/dev/null

# (c) gRPC: closed -c 50 for 10 s, then 1000/s through stalls
grpctarget -addr 127.0.0.1:18692 >/dev/null 2>&1 & tp=$!; sleep 1
G=127.0.0.1:18692; M=brench.target.Target/Echo
D='{"message":"hi"}'; DS='{"message":"hi","stallEveryS":2,"stallForMs":500}'
for r in $(seq $R); do
  timed c-brench-$r brench grpc $G --plaintext --allow-private --method $M --data "$D" -c 50 -d 10s --no-live --json $O/c-brench-$r.json
  timed c-ghz-$r ghz --insecure --call $M -d "$D" -c 50 -z 10s --connections 1 -O json $G
done
for r in $(seq $RS); do
  timed cs-brench-$r brench grpc $G --plaintext --allow-private --method $M --data "$DS" --rate 1000 -d 10s --no-live --json $O/cs-brench-$r.json
  timed cs-ghz-c50-$r ghz --insecure --call $M -d "$DS" --rps 1000 -c 50 -z 10s --connections 1 -O json $G
  timed cs-ghz-c1000-$r ghz --insecure --call $M -d "$DS" --rps 1000 -c 1000 -z 10s --connections 1 -O json $G
done
kill $tp; wait $tp 2>/dev/null
rm -rf $TMP
log DONE
