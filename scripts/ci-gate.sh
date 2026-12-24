#!/usr/bin/env bash
# ci-gate.sh ci|release SHA
#
# Refuses unless the checks of the kind asked completed with success for the
# tree of commit SHA (REL-015). Run before a tag is created and before any image
# is pushed, so a tag or an image never exists for a commit CI has not passed. A
# check still queued or running is a refusal, not a wait; so is one that was
# skipped or cancelled.
#
#   ci       "CI passed", the last job of ci.yml, which fails unless every other
#            job of it passed.
#   release  "Release checks passed", the last job of release-checks.yml:
#            mutation testing, the store's parity, long fuzzing and DAST. They
#            run on the release pull request.
#
# The same tree is tested once. First the run of the pull request that SHA
# merged is asked, when that pull request's head has the very tree of SHA
# (cigate -tree says how that is proven); then, for ci, the run of main.yml that
# a push of SHA to main or hotfix/* started, which tests a tree no pull request
# did. A same-named run from another app, workflow, event or fork is never
# evidence.
#
# Needs GH_TOKEN (checks, actions, contents and pull-requests: read) and GH_REPO.
# The required names are job names of the workflows (TestReleaseGateIsWired).
#
# Exit 0 passed, 1 not, 2 an answer that cannot be read.
set -euo pipefail

usage="usage: ci-gate.sh ci|release SHA"
kind=${1:?$usage} sha=${2:?$usage}
: "${GH_REPO:?GH_REPO must name the repository (owner/name)}"
: "${GH_TOKEN:?GH_TOKEN must be set (the job needs checks, actions, contents and pull-requests: read)}"
case $kind in
  ci) workflow=.github/workflows/ci.yml require="CI passed" ;;
  release) workflow=.github/workflows/release-checks.yml require="Release checks passed" ;;
  *)
    echo "$usage" >&2
    exit 2
    ;;
esac

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go build -o "$work/cigate" ./internal/release/cigate

# listings SHA: its workflow runs and check runs.
listings() {
  gh api --paginate --slurp "repos/$GH_REPO/actions/runs?head_sha=$1&per_page=100" >"$work/runs.json"
  gh api --paginate --slurp "repos/$GH_REPO/commits/$1/check-runs?per_page=100" >"$work/checks.json"
}

gh api "repos/$GH_REPO/commits/$sha" >"$work/commit.json"
gh api "repos/$GH_REPO/commits/$sha/pulls?per_page=100" >"$work/pulls.json"
if range=$("$work/cigate" -sha "$sha" -repo "$GH_REPO" -compare "$work"); then
  head=${range#*...}
  gh api "repos/$GH_REPO/commits/$head" >"$work/head.json"
  gh api "repos/$GH_REPO/commits/$head/pulls?per_page=100" >"$work/head-pulls.json"
  gh api "repos/$GH_REPO/compare/$range" >"$work/compare.json"
  listings "$head"
  code=0
  "$work/cigate" -sha "$sha" -repo "$GH_REPO" -workflow "$workflow" -tree "$work" \
    -workflow-runs "$work/runs.json" -require "$require" <"$work/checks.json" || code=$?
  if [[ $code -eq 0 && -n ${GITHUB_OUTPUT:-} ]]; then
    # The proven run, whose coverage main.yml hands to SonarCloud.
    jq -r --arg w "$workflow" 'first(.[].workflow_runs[] | select(.path == $w and .event == "pull_request" and .conclusion == "success")) | "run=\(.id)"' "$work/runs.json" >>"$GITHUB_OUTPUT"
  fi
  # A tree the pull request's run did not pass may have a run of its own.
  [[ $kind == ci && $code -eq 1 ]] || exit "$code"
fi
[[ $kind == ci ]] || exit 1
listings "$sha"
"$work/cigate" -sha "$sha" -repo "$GH_REPO" -workflow .github/workflows/main.yml \
  -workflow-runs "$work/runs.json" -require "CI / CI passed" <"$work/checks.json"
