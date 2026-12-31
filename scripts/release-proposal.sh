#!/usr/bin/env bash
# release-proposal.sh files BASE HEAD | prove BASE HEAD
#
# A release proposal changes what a release is called and nothing it is made of:
# version.txt, CHANGELOG.md and .release-please-manifest.json. Its tree is main's
# tested one plus these three, so CI does not test it a second time (ci.yml, the
# job change).
#
#   files  whether HEAD differs from BASE in these files alone: each modified
#          (not added, removed, renamed or made something else than a plain
#          file), and version.txt among them. Exit 0 yes, 1 no.
#   prove  whether HEAD is such a proposal on a commit BASE that CI passed, as
#          GitHub output lines: release=true with run, the id of the run that
#          tested BASE and holds its coverage, or release=false. It says why on
#          stderr. Anything it cannot read is a no: then the whole CI runs.
#
# prove needs GH_TOKEN (checks, actions and pull-requests: read) and GH_REPO, as
# scripts/ci-gate.sh does. CI_GATE and GH name others (release-proposal.test.sh).
# Exit 2 on a wrong call.
set -euo pipefail

[[ $# -eq 3 && ($1 == files || $1 == prove) ]] || { echo "usage: release-proposal.sh files|prove BASE HEAD" >&2; exit 2; }
base=$2 head=$3

files() {
  local rows bad
  rows=$(git diff-tree -r --no-renames --raw --no-abbrev "$base" "$head") || return 1
  [[ -n $rows ]] || { echo "nothing changed" >&2; return 1; }
  # ":100644 100644 SHA SHA M<tab>PATH" for each file, and no other line.
  bad=$(grep -vE $'^:100644 100644 [0-9a-f]+ [0-9a-f]+ M\t(version\\.txt|CHANGELOG\\.md|\\.release-please-manifest\\.json)$' <<<"$rows" || true)
  [[ -z $bad ]] || { echo "it changes more than a release's three files: $(head -n 3 <<<"$bad" | cut -f 2 | paste -s -d ' ' -)" >&2; return 1; }
  grep -q $'\tversion\\.txt$' <<<"$rows" || { echo "it does not change version.txt" >&2; return 1; }
}

no() { echo "the whole CI runs: $*" >&2; echo "release=false"; exit 0; }

prove() {
  local sha out run kept
  files || no "this is no release proposal"
  sha=$(git rev-parse "$base^{commit}") || no "its base cannot be read"
  out=$(mktemp)
  GITHUB_OUTPUT=$out "${CI_GATE:-scripts/ci-gate.sh}" "$sha" >&2 || no "CI has not passed its base $sha"
  run=$(sed -n 's/^run=\([0-9][0-9]*\)$/\1/p' "$out" | tail -n 1)
  rm -f "$out"
  [[ -n $run ]] || no "the run that tested its base $sha is not known"
  kept=$("${GH:-gh}" api "repos/${GH_REPO:-}/actions/runs/$run/artifacts?per_page=100" --jq '[.artifacts[] | select(.expired | not) | .name | select(. == "coverage" or . == "coverage-a11y-runner" or . == "coverage-offsite")] | unique | length') || no "the coverage of run $run cannot be read"
  [[ $kept == 3 ]] || no "run $run holds no coverage for SonarCloud"
  echo "a release proposal on $sha, which run $run tested" >&2
  printf 'release=true\nrun=%s\n' "$run"
}

"$1"
