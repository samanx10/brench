#!/bin/bash
# Runs every comparison of the reference-tools case study inside the
# brench-ref image. Target pinned to CPUs 0-3, load tool to CPUs 4-9, one
# target per section, tools interleaved within each round. Raw output: /out.
#   docker run --rm -v "$PWD/raw:/out" -v "$PWD:/ref:ro" brench-ref /ref/run.sh
set -u
O=/out; mkdir -p $O
T="taskset -c 4-9"
TIMEFORMAT='cpu user=%U sys=%S wall=%R'
log() { echo "$*" | tee -a $O/log.txt; }
timed() { # name cmd... : stdout to $O/name.out, cpu line to $O/name.cpu
  local n=$1; shift
  { time "$@" > $O/$n.out 2> $O/$n.err ; } 2> $O/$n.cpu
  log "$n exit=$? $(cat $O/$n.cpu)"
}
{ echo "nproc=$(nproc) $(uname -srm)"; oha --version; k6 version; vegeta -version | head -1; ghz --version; wrk2 -v 2>&1 | head -1; brench version; } > $O/versions.txt 2>&1

# (a) closed loop, max throughput, 50 connections, 10 s, 3 rounds
taskset -c 0-3 target -addr 127.0.0.1:18670 >/dev/null 2>&1 & tp=$!; sleep 1
U=http://127.0.0.1:18670/
for r in 1 2 3; do
  timed a-brench-$r $T brench run $U --allow-private -c 50 -d 10s --no-live --json $O/a-brench-$r.json
  timed a-oha-$r $T oha -c 50 -z 10s --no-tui --output-format json $U
  echo "GET $U" > /tmp/t.txt
  timed a-vegeta-$r sh -c "$T vegeta attack -targets=/tmp/t.txt -rate=0 -workers=50 -max-workers=50 -duration=10s > /tmp/v.bin; vegeta report -type=json /tmp/v.bin"
  timed a-k6-$r $T k6 run -q --vus 50 --duration 10s -e URL=$U --summary-export $O/a-k6-$r.json /ref/k6-closed.js
  timed a-wrk2-$r $T wrk2 -t6 -c50 -d10s -R1000000 --latency $U
done
kill $tp; wait $tp 2>/dev/null

# (b) constant rate 2000/s, 20 s, against 500 ms stalls every 2 s, 2 rounds
taskset -c 0-3 target -addr 127.0.0.1:18671 >/dev/null 2>&1 & tp=$!; sleep 1
S="http://127.0.0.1:18671/stall?every=2&for=500"
echo "GET $S" > /tmp/s.txt
for r in 1 2; do
  timed b-brench-$r $T brench run "$S" --allow-private --rate 2000 -d 20s --no-live --json $O/b-brench-$r.json
  timed b-oha-c50-$r $T oha -q 2000 -c 50 -z 20s --no-tui --output-format json "$S"
  timed b-oha-c50-corr-$r $T oha -q 2000 -c 50 -z 20s --latency-correction --no-tui --output-format json "$S"
  timed b-oha-c1000-$r $T oha -q 2000 -c 1000 -z 20s --no-tui --output-format json "$S"
  timed b-wrk2-c50-$r $T wrk2 -t4 -c50 -d20s -R2000 --latency "$S"
  timed b-wrk2-c1000-$r $T wrk2 -t4 -c1000 -d20s -R2000 --latency "$S"
  timed b-k6-$r $T k6 run -q -e URL="$S" -e RATE=2000 -e DUR=20s --summary-export $O/b-k6-$r.json /ref/k6-rate.js
  timed b-vegeta-$r sh -c "$T vegeta attack -targets=/tmp/s.txt -rate=2000 -duration=20s > /tmp/vs.bin; vegeta report -type=json /tmp/vs.bin"
done
kill $tp; wait $tp 2>/dev/null

# (c) gRPC: closed -c 50 for 10 s, then 1000/s through stalls, against grpctarget
taskset -c 0-3 grpctarget -addr 127.0.0.1:18672 >/dev/null 2>&1 & tp=$!; sleep 1
G=127.0.0.1:18672; M=brench.target.Target/Echo
D='{"message":"hi"}'; DS='{"message":"hi","stallEveryS":2,"stallForMs":500}'
for r in 1 2 3; do
  timed c-brench-$r $T brench grpc $G --plaintext --allow-private --method $M --data "$D" -c 50 -d 10s --no-live --json $O/c-brench-$r.json
  timed c-ghz-$r $T ghz --insecure --call $M -d "$D" -c 50 -z 10s --connections 1 -O json $G
done
for r in 1 2; do
  timed cs-brench-$r $T brench grpc $G --plaintext --allow-private --method $M --data "$DS" --rate 1000 -d 10s --no-live --json $O/cs-brench-$r.json
  timed cs-ghz-c50-$r $T ghz --insecure --call $M -d "$DS" --rps 1000 -c 50 -z 10s --connections 1 -O json $G
  timed cs-ghz-c1000-$r $T ghz --insecure --call $M -d "$DS" --rps 1000 -c 1000 -z 10s --connections 1 -O json $G
done
kill $tp; wait $tp 2>/dev/null
log DONE
