#!/usr/bin/env bash
# load-test.sh PROFILE [REPORT]
#
# The soak, stress, spike and fault-injection scenarios on the test stack
# (TST-007, issue #19; docs/load-tests.md). PROFILE is nightly (load-nightly.yml)
# or pr (a few minutes, for a change on a developer's machine).
#
# It starts compose.yaml plus test/load/compose.yaml (the fault proxy and an
# access store in the throwaway database), issues two throwaway keys, runs
# internal/testkit/loadrun against that stack, writes the Markdown report to
# REPORT (default load-report.md) and its figures beside it (REPORT with .json
# for .md), and tears the stack and its volume down on every exit path. The
# keys and the generated passwords are never printed.
#
# LOADRUN_PREVIOUS, when set, names the previous main run's figures
# (scripts/load-previous.sh fetches them); the report compares this run with
# them and a p95 or p99 regression beyond the tolerance fails it (TST-021).
#
# LOADRUN_SCENARIOS, when set, names the scenarios to run, comma-separated
# (one shard of load-nightly.yml, which runs the catalogue as parallel jobs
# each); the run is then a shard, whose report leaves the comparison to loadrun
# merge, unless LOADRUN_PREVIOUS is set too: these scenarios alone are then
# compared, as the second machine of load-nightly.yml does.
#
# LOADRUN_ELSEWHERE, when set, names a file for the scenarios that missed
# nothing but a share of what this machine answered (empty when none did).
# They do not fail the run: whoever sets it runs them again, LOADRUN_SCENARIOS
# naming them, on a second machine, and fails when they miss it there too
# (load-nightly.yml).
#
# Only this machine's loopback is a target: the runner refuses every host
# that is not on test/load/allow-list.txt, and this script refuses an
# LOADRUN_API, LOADRUN_CACHED_API or LOADRUN_PROXY that is not the loopback
# (TST-010).
#
# Exit 0 when every scenario passed, 1 when one failed, 2 on a usage error
# or a refused target.
set -euo pipefail

cd "$(dirname "$0")/.."

profile=${1:-}
report=${2:-load-report.md}
API_URL="${LOADRUN_API:-http://[::1]:8080}"
CACHED_URL="${LOADRUN_CACHED_API:-http://[::1]:8081}"
HEALTH_URL="${LOADRUN_HEALTH:-http://[::1]:8082}"
PROXY_URL="${LOADRUN_PROXY:-http://[::1]:8474}"
loopback='^http://(localhost|127\.0\.0\.1|\[::1\]):[0-9]+$'

[[ $profile == pr || $profile == nightly ]] || { echo "usage: load-test.sh pr|nightly [REPORT]" >&2; exit 2; }
[[ $API_URL =~ $loopback ]] || { echo "FAIL: LOADRUN_API must be this machine's loopback, not $API_URL" >&2; exit 2; }
[[ $CACHED_URL =~ $loopback ]] || { echo "FAIL: LOADRUN_CACHED_API must be this machine's loopback, not $CACHED_URL" >&2; exit 2; }
[[ $HEALTH_URL =~ $loopback ]] || { echo "FAIL: LOADRUN_HEALTH must be this machine's loopback, not $HEALTH_URL" >&2; exit 2; }
[[ $PROXY_URL =~ $loopback ]] || { echo "FAIL: LOADRUN_PROXY must be this machine's loopback, not $PROXY_URL" >&2; exit 2; }

export COMPOSE_FILE=compose.yaml:test/load/compose.yaml
compose=(docker compose -f compose.yaml -f test/load/compose.yaml)

if [[ ! -f .env ]]; then
  export POSTGRES_PASSWORD="${POSTGRES_PASSWORD:-$(openssl rand -hex 16)}"
  export API_READER_PASSWORD="${API_READER_PASSWORD:-$(openssl rand -hex 16)}"
fi
: "${API_ACCESS_PASSWORD:=$(openssl rand -hex 16)}"
export API_ACCESS_PASSWORD
export VFAPI_AUTH_PEPPER="${VFAPI_AUTH_PEPPER:-$(openssl rand -hex 32)}"

teardown() {
  local code=$?
  if [[ $code -ne 0 ]]; then "${compose[@]}" logs --no-color --tail 60 || true; fi
  "${compose[@]}" down --volumes --remove-orphans >/dev/null 2>&1 || true
  exit "$code"
}
scripts/compose-guard.sh

trap teardown EXIT

"${compose[@]}" up --detach --build --wait --wait-timeout 300

sql() { "${compose[@]}" exec -T db psql -U owner -d test_contract -v ON_ERROR_STOP=1 -tAqc "$1"; }
keys() { "${compose[@]}" exec -T api /app keys "$@"; }

sources=$(sql "select string_agg(source_ref, ',' order by source_ref) from contract.source where review_signed_on is not null")
place=$(sql "select place_id from contract.place where withdrawn_at is null order by prominence desc, place_id limit 1")
[[ -n $sources && -n $place ]] || { echo "FAIL: the fixture set has no signed-off source or no place" >&2; exit 1; }

keys plan -name load -use-class commercial -tier standard -scopes places,energy,parking -sources "$sources" \
  -rate 100000 -burst 100000 -actor load-test >/dev/null
# The second line of keys issue is the key; it goes into the environment of
# the runner and nowhere else.
LOADRUN_KEY=$(keys issue -plan load -label load-warm -contact ops@example.test -actor load-test | sed -n 2p)
LOADRUN_COLD_KEY=$(keys issue -plan load -label load-cold -contact ops@example.test -actor load-test | sed -n 2p)
[[ -n $LOADRUN_KEY && -n $LOADRUN_COLD_KEY ]] || { echo "FAIL: the key tool issued no key" >&2; exit 1; }
export LOADRUN_KEY LOADRUN_COLD_KEY

# The settings of the instances under test, read from the compose file that
# sets them: the runner judges the breaker and the stale answers against
# these. Each is set once in that file.
setting() {
  local v
  v=$(sed -n "s/^ *VFAPI_$1: *\"\{0,1\}\([^\"]*\)\"\{0,1\} *$/\1/p" test/load/compose.yaml)
  [[ -n $v && $v != *$'\n'* ]] || { echo "test/load/compose.yaml sets VFAPI_$1 not exactly once" >&2; exit 2; }
  printf '%s' "$v"
}
brk_failures=$(setting BREAKER_FAILURE_THRESHOLD) || exit 2
brk_open_for=$(setting BREAKER_OPEN_FOR) || exit 2
brk_probes=$(setting BREAKER_HALF_OPEN_PROBES) || exit 2
stale_for=$(setting CACHE_STALE_IF_ERROR_PARKING) || exit 2
max_age_parking=$(setting CACHE_MAX_AGE_PARKING) || exit 2
max_age_energy=$(setting CACHE_MAX_AGE_ENERGY) || exit 2
versions_ttl=$(setting CACHE_VERSIONS_TTL) || exit 2
previous=()
[[ -n ${LOADRUN_PREVIOUS:-} ]] && previous=(-previous "$LOADRUN_PREVIOUS")
[[ -n ${LOADRUN_SCENARIOS:-} ]] && previous+=(-scenarios "$LOADRUN_SCENARIOS")
[[ -n ${LOADRUN_SCENARIOS:-} && -z ${LOADRUN_PREVIOUS:-} ]] && previous+=(-shard)
[[ -n ${LOADRUN_ELSEWHERE:-} ]] && previous+=(-elsewhere "$LOADRUN_ELSEWHERE")
go run ./internal/testkit/loadrun -profile "$profile" -report "$report" -api "$API_URL" -proxy "$PROXY_URL" -place "$place" \
  -breaker-failures "$brk_failures" -breaker-open-for "$brk_open_for" -breaker-probes "$brk_probes" \
  -cached-api "$CACHED_URL" -health "$HEALTH_URL" -stale-if-error "$stale_for" \
  -max-age-parking "$max_age_parking" -max-age-energy "$max_age_energy" -versions-ttl "$versions_ttl" \
  -compose-files compose.yaml,test/load/compose.yaml ${previous[@]+"${previous[@]}"}
