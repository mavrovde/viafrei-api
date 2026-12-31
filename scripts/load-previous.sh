#!/usr/bin/env bash
# load-previous.sh DIR PROFILE
#
# Fetches what a load run on main is compared with (TST-021, issue #80;
# docs/load-tests.md) into DIR, as DIR/load-report.json, for the runner's
# -previous: the figures of the newest green night of the PROFILE budget (pr or
# nightly), each class's p95 and p99 raised to the slowest of the green nights
# of the last 30 days, at most the newest ten.
#
# Why the slowest of several nights and not the night before: each night runs on
# another hosted machine, and the same code answered with a p95 of 8 ms on one
# and 26 ms on the next (6 and 20 December 2026), so a tolerance of 10 % over one
# night judges the machine. And why 30 days: only a green night is a baseline,
# so one lucky machine stayed the baseline for five weeks and made each run
# after it red. With fewer than five nights there is nothing to compare with: the
# run is judged on the absolute budgets alone, and says so.
#
# A night whose figures are missing, expired or of another budget is passed over
# by name. A run list, an artifact list or a download that fails, an answer that
# is not a run id, and figures that cannot be read are errors, exit 1, and never
# read as "no previous run". It reads the repository named by REPO with the gh
# CLI and the token in GH_TOKEN. GH names another gh (the self-test).
#
# Exit 0 when the figures were fetched or there are too few, 1 when GitHub or a
# file could not be read, 2 on a usage error.
set -euo pipefail

dir=${1:-}
profile=${2:-}
[[ -n $dir && $# -eq 2 && ($profile == pr || $profile == nightly) ]] || {
  echo "usage: load-previous.sh DIR pr|nightly" >&2
  exit 2
}
[[ -n ${REPO:-} ]] || { echo "FAIL: REPO must name the repository (owner/name)" >&2; exit 2; }
gh=${GH:-gh}
limit=10 fewest=5

if ! ids=$("$gh" run list -R "$REPO" --workflow load-nightly.yml --branch main --status success --limit "$limit" \
  --json databaseId,createdAt --jq '.[] | select((.createdAt | fromdateiso8601) > now - 30 * 86400) | .databaseId'); then
  echo "FAIL: the nightly load runs of main could not be listed" >&2
  exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
nights=() names=()
for id in $ids; do
  if [[ ! $id =~ ^[0-9]+$ ]]; then
    echo "FAIL: the run list answered something that is not a run id" >&2
    exit 1
  fi
  if ! expired=$("$gh" api "repos/$REPO/actions/runs/$id/artifacts" \
    --jq '[.artifacts[] | select(.name == "load-nightly") | .expired | tostring][0] // "none"'); then
    echo "FAIL: the artifacts of nightly load run $id could not be listed" >&2
    exit 1
  fi
  case $expired in
    true | none)
      # A night that found nothing new to run left no figures either.
      echo "load-previous: nightly load run $id left no figures (expired: $expired); passed over"
      continue ;;
    false) ;;
    *)
      echo "FAIL: the artifact list of nightly load run $id answered neither expired nor not" >&2
      exit 1 ;;
  esac
  if ! "$gh" run download "$id" -R "$REPO" -n load-nightly -D "$tmp/$id"; then
    echo "FAIL: the artifact of nightly load run $id could not be downloaded" >&2
    exit 1
  fi
  f=$tmp/$id/load-report.json
  if [[ ! -f $f ]]; then
    echo "load-previous: nightly load run $id left no figures (no load-report.json); passed over"
    continue
  fi
  if ! got=$(jq -er 'select(.scenarios | type == "array") | .profile' "$f" 2>/dev/null); then
    echo "FAIL: the figures of nightly load run $id cannot be read" >&2
    exit 1
  fi
  if [[ $got != "$profile" ]]; then
    echo "load-previous: nightly load run $id is of the $got budget, not $profile; passed over"
    continue
  fi
  nights+=("$f") names+=("$id")
done
if [[ ${#nights[@]} -lt $fewest ]]; then
  echo "load-previous: ${#nights[@]} green night(s) of the $profile budget in the last 30 days, fewer than $fewest; nothing to compare with"
  exit 0
fi

mkdir -p "$dir"
# minCompared answers make a percentile (internal/testkit/loadrun/figures.go).
jq -s '
  . as $nights
  | .[0]
  | .scenarios |= map(.name as $s | .classes |= map(.class as $c
      | [$nights[].scenarios[] | select(.name == $s) | .classes[] | select(.class == $c and .ok_answers >= 20)] as $same
      | .p95_ms = ([.p95_ms, $same[].p95_ms] | max)
      | .p99_ms = ([.p99_ms, $same[].p99_ms] | max)))
' "${nights[@]}" >"$dir/load-report.json"
echo "load-previous: the slowest p95 and p99 of the green nights ${names[*]} ($profile budget) are in $dir/load-report.json"
