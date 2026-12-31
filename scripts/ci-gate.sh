#!/usr/bin/env bash
# ci-gate.sh SHA
#
# Refuses unless "CI passed", the last job of ci.yml, which fails unless every
# other job of it passed, completed with success for the tree of commit SHA
# (REL-015). Run before a tag is created and before any image
# is pushed, so a tag or an image never exists for a commit CI has not passed. A
# check still queued or running is a refusal, not a wait; so is one that was
# skipped or cancelled. What takes long runs at night, and a release asks for it
# with scripts/night.sh clear.
#
# The same tree is tested once. First the run of the pull request that SHA
# merged is asked, when that pull request's head has the very tree of SHA
# (cigate -tree says how that is proven); then the run of main.yml that
# a push of SHA to main or hotfix/* started, which tests a tree no pull request
# did. A same-named run from another app, workflow, event or fork is never
# evidence.
#
# Needs GH_TOKEN (checks, actions, contents and pull-requests: read) and GH_REPO.
# The required names are job names of the workflows (TestReleaseGateIsWired).
# With GITHUB_OUTPUT set it writes run, the id of the run that is the proof.
#
# Exit 0 passed, 1 not, 2 an answer that cannot be read.
set -euo pipefail

sha=${1:?usage: ci-gate.sh SHA}
workflow=.github/workflows/ci.yml require="CI passed"
: "${GH_REPO:?GH_REPO must name the repository (owner/name)}"
: "${GH_TOKEN:?GH_TOKEN must be set (the job needs checks, actions, contents and pull-requests: read)}"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go build -o "$work/cigate" ./internal/release/cigate

# listings SHA: its workflow runs and check runs.
listings() {
  gh api --paginate --slurp "repos/$GH_REPO/actions/runs?head_sha=$1&per_page=100" >"$work/runs.json"
  gh api --paginate --slurp "repos/$GH_REPO/commits/$1/check-runs?per_page=100" >"$work/checks.json"
}

# proven WORKFLOW EVENT: writes the id of the newest green run that is the proof.
proven() {
  [[ -n ${GITHUB_OUTPUT:-} ]] || return 0
  jq -r --arg w "$1" --arg e "$2" 'first(.[].workflow_runs[] | select(.path == $w and .event == $e and .conclusion == "success")) | "run=\(.id)"' "$work/runs.json" >>"$GITHUB_OUTPUT"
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
  # The proven run, whose coverage main.yml hands to SonarCloud.
  if [[ $code -eq 0 ]]; then proven "$workflow" pull_request; fi
  # A tree the pull request's run did not pass may have a run of its own.
  [[ $code -eq 1 ]] || exit "$code"
fi
listings "$sha"
"$work/cigate" -sha "$sha" -repo "$GH_REPO" -workflow .github/workflows/main.yml \
  -workflow-runs "$work/runs.json" -require "CI / CI passed" <"$work/checks.json"
proven .github/workflows/main.yml push
