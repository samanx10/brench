#!/bin/sh
# Connection pacing check on macOS (Sprint 7), the s5-polish Linux method:
# cold target per run, paced (--max-dials-per-sec 500 = the Windows default,
# burst 50) vs unpaced (the macOS default), 7 interleaved pairs, 3 s runs.
# Listen queue: the macOS default (kern.ipc.somaxconn).
set -u
B=/tmp/brench-proof
cd $B/pace
TAG=macos
echo "somaxconn=$(sysctl -n kern.ipc.somaxconn) ncpu=$(sysctl -n hw.ncpu) $(uname -sr) ulimit-n=$(ulimit -n)" > env-$TAG.txt
run() { # name pace args...
  name=$1; pace=$2; shift 2
  $B/target -addr 127.0.0.1:18665 >/dev/null 2>&1 &
  tp=$!
  sleep 0.5
  if [ "$pace" = on ]; then pf="--max-dials-per-sec 500"; else pf=""; fi
  $B/brench "$@" --allow-private --no-live $pf --json out/$TAG-$name-$pace-$i.json >/dev/null 2>&1
  echo "$TAG $name $pace $i exit=$?"
  kill $tp; wait $tp 2>/dev/null
}
mkdir -p out
for i in 1 2 3 4 5 6 7; do
  for p in on off; do
    run closed1000 $p http://127.0.0.1:18665/ -c 1000 -d 3s
    run open1000 $p http://127.0.0.1:18665/ --rate 1000 -d 3s
    run open1000stall $p "http://127.0.0.1:18665/stall?every=2&for=500" --rate 1000 -d 3s
  done
done
echo DONE
