#!/usr/bin/env bash
# ci-stress.sh: run the test suite the way a slow, shared CI runner would.
#
# Each round copies the tracked files of the working tree (uncommitted edits
# included) into a fresh golang container limited to N CPUs and runs
# `go test -p 4 -cpu 1,2 -count=COUNT` with GOMAXPROCS=4: like a 4-vCPU
# runner whose CPUs are shared, four test binaries each schedule for more CPUs
# than they get and the CPU quota throttles them, so a test that measures the
# scheduler instead of brench fails here first. The host module cache is
# mounted read only with GOPROXY=off: nothing is downloaded and nothing on the
# host changes.
# Every container runs with --rm.
#
# Usage: scripts/ci-stress.sh [-c "1 2"] [-n 5] [-g 4] [-u 1,2] [-f] [-p ./...] [-r 'TestName']
#   -c  CPU limits to try, one container each (default "1 2")
#   -n  -count per run (default 5)
#   -g  GOMAXPROCS and go test -p, whatever the CPU limit (default 4)
#   -u  go test -cpu list (default 1,2; "" leaves GOMAXPROCS alone)
#   -f  full suite: drop -short (the real-network timing tests run too)
#   -p  packages (default ./...)
#   -r  -run pattern
# Logs go to $CI_STRESS_OUT (default ./ci-stress-out, git-ignored); a summary of
# failing tests prints at the end. Exit status 1 when any round failed.
set -euo pipefail

cpus="1 2"
count=5
short=-short
pkgs=./...
run=
procs=4
cpulist=1,2
while getopts "c:n:g:u:fp:r:" opt; do
	case $opt in
	c) cpus=$OPTARG ;;
	n) count=$OPTARG ;;
	g) procs=$OPTARG ;;
	u) cpulist=$OPTARG ;;
	f) short= ;;
	p) pkgs=$OPTARG ;;
	r) run=$OPTARG ;;
	*) sed -n '2,23p' "$0"; exit 2 ;;
	esac
done

root=$(git rev-parse --show-toplevel)
cd "$root"
image=golang:$(sed -n 's/^go //p' go.mod)
out=${CI_STRESS_OUT:-$root/ci-stress-out}
mkdir -p "$out"
modcache=$(go env GOMODCACHE 2>/dev/null || true)
mounts=()
env=(-e GOFLAGS=-mod=mod -e CGO_ENABLED=0 -e GOMAXPROCS="$procs")
if [ -n "$modcache" ] && [ -d "$modcache" ]; then
	mounts=(-v "$modcache:/go/pkg/mod:ro")
	env+=(-e GOPROXY=off)
fi
args=(test -p "$procs" -count="$count" -timeout 30m)
[ -n "$short" ] && args+=("$short")
[ -n "$cpulist" ] && args+=(-cpu "$cpulist")
[ -n "$run" ] && args+=(-run "$run")

failed=0
for c in $cpus; do
	log=$out/linux-cpus$c.log
	cmd="go $(printf '%q ' "${args[@]}")$pkgs"
	echo "== linux, --cpus=$c: $cmd (log: $log)"
	# The tar stream carries the tree; /src is a tmpfs, so each round starts clean.
	if git ls-files -z | tar --null -T - -cf - |
		MSYS_NO_PATHCONV=1 docker run --rm -i --cpus="$c" "${mounts[@]}" "${env[@]}" \
			--tmpfs /src:exec,size=2g "$image" \
			sh -c "tar -xf - -C /src && cd /src && $cmd" >"$log" 2>&1; then
		echo "   ok"
	else
		failed=1
		echo "   FAILED:"
		grep -E '^(--- FAIL|FAIL|panic:)' "$log" | sort | uniq -c | sed 's/^/   /' || true
	fi
done
exit $failed
