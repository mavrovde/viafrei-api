#!/usr/bin/env bash
# parity-shards.sh OUT [N]
#
# The store's parity set as CI runs it (the parity-shard and parity jobs of
# release-checks.yml), on this machine: N shards (default 6, as its matrix) side by side, each into a
# profile and a -parity.ran file of its own, then judged together by
# paritygather and merged into OUT. Shard 1 is the world shard: the test
# named by world below, alone; shards 2 to N split the package's other
# tests, each test in one shard (shard_integration_test.go,
# TestTheShardsPartitionThePackage). A shard that fails, or a statement no
# shard proves, fails the script; the shards' logs and wall times are kept
# beside OUT and each shard's time is printed.
set -euo pipefail

out=${1:?usage: parity-shards.sh OUT [N]}
n=${2:-6}
world=TestResolveTheWorldOverTheStatements
dir=$(dirname "$out")/parity-shards
rm -rf "$dir"
mkdir -p "$dir"

# shard K: one shard's go test, its wall time in seconds written beside its log.
shard() {
  local k=$1 start rc=0
  start=$(date +%s)
  go test -count=1 -tags integration -covermode=atomic -coverpkg=./... -coverprofile="$dir/coverage-parity-$k.out" \
    ./internal/adapters/store -args -parity -parity.shard="$k/$n" -parity.ran="$PWD/$dir/parity-ran-$k.json" \
    >"$dir/shard-$k.log" 2>&1 || rc=$?
  echo $(($(date +%s) - start)) >"$dir/shard-$k.secs"
  return "$rc"
}

pids=()
for k in $(seq 1 "$n"); do
  shard "$k" &
  pids+=("$!")
done
failed=0
for k in $(seq 1 "$n"); do
  what="shard $k/$n"
  if [[ $k -eq 1 ]]; then
    what="$what ($world alone)"
  fi
  if ! wait "${pids[$((k - 1))]}"; then
    echo "parity-shards: $what failed after $(command cat "$dir/shard-$k.secs")s; its log: $dir/shard-$k.log" >&2
    failed=1
  else
    echo "parity-shards: $what passed in $(command cat "$dir/shard-$k.secs")s" >&2
  fi
done
if [[ $failed -ne 0 ]]; then
  exit 1
fi

ran=() profiles=()
for k in $(seq 1 "$n"); do
  ran+=("$dir/parity-ran-$k.json")
  profiles+=("$dir/coverage-parity-$k.out")
done
go run ./internal/testkit/paritygather "${ran[@]}"
go run ./internal/testkit/covergate -min 0 -exclusions test/coverage-exclusions.txt -o "$out" "${profiles[@]}" >/dev/null
