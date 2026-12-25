#!/bin/sh
# macOS live-view check: BSD script(1) gives brench a real pty; Ctrl-C is typed
# into it (the line discipline turns it into SIGINT for the foreground job),
# then scripts/ttycheck analyze replays the capture on an emulated screen.
set -u
B=/tmp/brench-proof
cd $B/tty
$B/target -addr 127.0.0.1:18660 >/dev/null 2>&1 & t1=$!
$B/target -addr 127.0.0.1:18661 >/dev/null 2>&1 & t2=$!
$B/fakellm -addr 127.0.0.1:18662 -ttft 50ms -itl 10ms -tokens 32 >/dev/null 2>&1 & t3=$!
sleep 1
cap() { # kind cols stopafter cmd...
  kind=$1; cols=$2; stop=$3; shift 3
  name=script-macos-$kind-$cols
  (sleep $stop; printf '\003'; sleep 8) | script -q $name.typescript sh -c "stty cols $cols rows 32; $*; echo \"EXIT=\$?\"" >/dev/null 2>&1
  code=$(LC_ALL=C tr -d '\r' < $name.typescript | LC_ALL=C sed -n 's/.*EXIT=\([0-9][0-9]*\).*/\1/p' | tail -1)
  echo "== $name exit=$code"
  $B/ttycheck analyze -cols $cols -kind $kind -exit "${code:--1}" -out . -name $name $name.typescript 2>&1
}
for c in 80 120; do
  cap run $c 5 "$B/brench run http://127.0.0.1:18660/ --allow-private --rate 500 -d 30s --live"
  cap vs $c 7 "$B/brench vs http://127.0.0.1:18660/ 'http://127.0.0.1:18661/sleep?ms=2' --allow-private --rate 200 --round 2s --rounds 6 --live"
  cap llm $c 6 "$B/brench llm --base-url http://127.0.0.1:18662/v1 --model fake --allow-private -c 1,2,4 -d 4s --live"
done
kill $t1 $t2 $t3
echo DONE
