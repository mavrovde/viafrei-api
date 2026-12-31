#!/usr/bin/env bash
# load-previous.test.sh
#
# The self-test of scripts/load-previous.sh (TST-021, issue #80), behind a gh
# stub that answers like GitHub and applies the script's own --jq filters
# with jq: the slowest p95 and p99 of five green nights and more is the
# baseline; a night without figures, expired, of the other budget or older than
# 30 days is passed over; fewer than five write nothing and say so; a run list,
# an artifact list or a download that fails, an answer that is not a run id, and
# figures that cannot be read are errors and never "no previous run"; a missing
# argument, an unknown budget or no REPO is a usage error.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
pass=0 fail=0

# The stub. STUB_LIST is the run list's JSON (STUB_LIST_FAIL=1 fails it).
# Run N's artifact is the directory $STUB_RUNS/N, whose files the download
# copies into -D (STUB_DOWNLOAD_FAIL=1 fails it); its artifact list is
# $STUB_RUNS/N.artifacts.json when present, else one live load-nightly
# artifact (STUB_API_FAIL=1 fails it).
cat > "$tmp/gh" <<'EOF'
#!/usr/bin/env bash
echo "$*" >> "$STUB_LOG"
filter=.
args=("$@")
for ((i = 0; i < ${#args[@]}; i++)); do
  [[ ${args[i]} == --jq ]] && filter=${args[i + 1]}
done
case "$1 $2" in
  "run list")
    [[ ${STUB_LIST_FAIL:-} == 1 ]] && exit 1
    printf '%s' "${STUB_LIST:-[]}" | jq -r "$filter" ;;
  "api "*)
    [[ ${STUB_API_FAIL:-} == 1 ]] && exit 1
    id=${2#*/runs/}; id=${id%%/*}
    f=$STUB_RUNS/$id.artifacts.json
    if [[ -f $f ]]; then jq -r "$filter" "$f"; else
      echo '{"artifacts":[{"name":"load-report","expired":true},{"name":"load-nightly","expired":false}]}' | jq -r "$filter"
    fi ;;
  "run download")
    [[ ${STUB_DOWNLOAD_FAIL:-} == 1 ]] && exit 1
    id=$3
    while [[ $# -gt 0 && $1 != -D ]]; do shift; done
    mkdir -p "$2"
    cp -R "$STUB_RUNS/$id/." "$2" ;;
  *) exit 3 ;;
esac
EOF
chmod +x "$tmp/gh"
runs=$tmp/runs
export GH=$tmp/gh STUB_LOG=$tmp/log STUB_RUNS=$runs REPO=owner/repo
# figures ID P95 P99 [OK [PROFILE]]: one night's figures of the soak's class near.
figures() {
  mkdir -p "$runs/$1"
  jq -n --argjson a "$2" --argjson b "$3" --argjson ok "${4:-100}" --arg p "${5:-nightly}" --argjson n "$1" \
    '{version: 1, profile: $p, scenarios: [{name: "soak", passed: true, classes: [{class: "near", requests: $n, ok_answers: $ok, p95_ms: $a, p99_ms: $b}]}]}' > "$runs/$1/load-report.json"
}
figures 1 8 20; figures 2 26 30; figures 3 9 40; figures 4 7 10; figures 5 8 11; figures 6 90 90; figures 7 5 5 100 pr; figures 8 99 99 19
mkdir -p "$runs"/{9,10,11,12}
echo report > "$runs/9/load-report.md"
echo '{"artifacts":[{"name":"load-nightly","expired":true}]}' > "$runs/10.artifacts.json"
echo '{"artifacts":[{"name":"other","expired":false}]}' > "$runs/11.artifacts.json"
echo 'not json' > "$runs/12/load-report.json"
echo '{"artifacts":[{"name":"load-nightly","expired":"maybe"}]}' > "$runs/13.artifacts.json"

list() { # list ID...: the run list's JSON, newest first; ID@DAYS is that old, else one day
  local id
  for id in "$@"; do echo "${id/@/ }"; done |
    jq -R -s -c 'split("\n") | map(select(. != "") | split(" ") | {databaseId: .[0], createdAt: (now - ((.[1] // "1") | tonumber) * 86400 | floor | todateiso8601)})'
}

# expect CODE NAME OUTPUT_FRAGMENT PROFILE [VAR=VALUE...]: runs the script
# into a fresh directory with the given stub settings.
expect() {
  local code=$1 name=$2 want=$3 prof=$4 out got
  shift 4
  rm -rf "$tmp/prev" "$tmp/log"
  out=$(env "$@" bash "$here/load-previous.sh" "$tmp/prev" "$prof" 2>&1)
  got=$?
  if [[ $got -eq $code && $out == *"$want"* ]]; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1)); echo "FAIL: $name: exit $got, want $code; output: $out"
  fi
}
check() { # check NAME CONDITION...
  local name=$1
  shift
  if "$@"; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: $name"; fi
}
nofile() { ! test -e "$tmp/prev/load-report.json"; }
is() { test "$(jq -c '.scenarios[0].classes[0] | [.requests, .p95_ms, .p99_ms]' "$tmp/prev/load-report.json")" = "$1"; }

expect 0 "five green nights" "the slowest p95 and p99 of the green nights 1 2 3 4 5 (nightly budget)" nightly STUB_LIST="$(list 1 2 3 4 5)"
check "the newest night's figures with the slowest p95 and p99" is '[1,26,40]'
check "the newest ten green runs of the workflow on main are listed" \
  grep -q -- "run list -R owner/repo --workflow load-nightly.yml --branch main --status success --limit 10" "$tmp/log"
check "the load-nightly artifact is downloaded" grep -q -- "run download 1 -R owner/repo -n load-nightly -D" "$tmp/log"
expect 0 "a night older than 30 days is no baseline" "nights 1 2 3 4 5 (" nightly STUB_LIST="$(list 1 2 3 4 5 6@31)"
check "…its figures are not read" is '[1,26,40]'
expect 0 "one of 29 days is" "nights 1 2 3 4 5 6 (" nightly STUB_LIST="$(list 1 2 3 4 5 6@29)"
expect 0 "nights without figures and of the other budget are passed over" "nights 1 2 3 4 5 (" nightly STUB_LIST="$(list 7 9 10 11 1 2 3 4 5)"
for want in "run 7 is of the pr budget, not nightly" "run 9 left no figures (no load-report.json)" "run 10 left no figures (expired: true)" "run 11 left no figures (expired: none)"; do
  check "…by name: $want" grep -qF "$want" <(STUB_LIST=$(list 7 9 10 11) bash "$here/load-previous.sh" "$tmp/prev" nightly 2>&1)
done
expect 0 "a percentile of too few answers raises nothing" "nights 1 8 3 4 5 (" nightly STUB_LIST="$(list 1 8 3 4 5)"
check "…the others do" is '[1,9,40]'
expect 0 "four nights are too few" "4 green night(s) of the nightly budget in the last 30 days, fewer than 5; nothing to compare with" nightly STUB_LIST="$(list 1 2 3 4)"
check "too few: no file" nofile
expect 0 "no night at all" "0 green night(s)" nightly STUB_LIST='[]'
check "no night: no file, no download" bash -c "! test -e '$tmp/prev/load-report.json' && ! grep -q 'run download' '$tmp/log'"

expect 1 "figures that cannot be read are an error" "the figures of nightly load run 12 cannot be read" nightly STUB_LIST="$(list 12 1 2 3 4 5)"
check "…and write nothing" nofile
expect 1 "a failed run list is an error" "could not be listed" nightly STUB_LIST_FAIL=1
expect 1 "an answer that is not a run id is an error" "not a run id" nightly STUB_LIST="$(list '<html>')"
expect 1 "a failed artifact list is an error" "artifacts of nightly load run 1 could not be listed" nightly STUB_LIST="$(list 1)" STUB_API_FAIL=1
expect 1 "an artifact list that answers neither is an error" "answered neither expired nor not" nightly STUB_LIST="$(list 13)"
expect 1 "a failed download is an error" "run 1 could not be downloaded" nightly STUB_LIST="$(list 1)" STUB_DOWNLOAD_FAIL=1
check "a failed download writes nothing" nofile

expect 2 "an unknown budget is a usage error" "usage:" soak
expect 2 "no REPO is a usage error" "REPO must" nightly REPO=
bash "$here/load-previous.sh" >/dev/null 2>&1; check "no directory is a usage error" test $? -eq 2
bash "$here/load-previous.sh" "$tmp/prev" nightly x >/dev/null 2>&1; check "three arguments are a usage error" test $? -eq 2

echo "load-previous self-test: $pass passed, $fail failed"
[[ $fail -eq 0 && $pass -ge 30 ]]
