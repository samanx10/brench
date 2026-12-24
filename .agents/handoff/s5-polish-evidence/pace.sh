#!/bin/sh
# Connection pacing check on Linux: cold target per run, paced (default) vs unpaced.
set -u
cd /w
mkdir -p out
echo "somaxconn=$(cat /proc/sys/net/core/somaxconn) nproc=$(nproc) $(uname -r)" > out/env-$TAG.txt
run() { # name pace args...
  name=$1; pace=$2; shift 2
  ./target -addr 127.0.0.1:18405 >/dev/null 2>&1 &
  tp=$!
  sleep 0.5
  if [ "$pace" = off ]; then pf="--max-dials-per-sec 0"; else pf=""; fi
  ./brench "$@" --allow-private --no-live $pf --json out/$TAG-$name-$pace-$i.json >/dev/null 2>&1
  echo "$TAG $name $pace $i exit=$?"
  kill $tp; wait $tp 2>/dev/null
}
for i in 1 2 3 4 5 6 7; do
  for p in on off; do
    run closed1000 $p http://127.0.0.1:18405/ -c 1000 -d 3s
    run open1000 $p http://127.0.0.1:18405/ --rate 1000 -d 3s
    run open1000stall $p "http://127.0.0.1:18405/stall?every=2&for=500" --rate 1000 -d 3s
  done
done
