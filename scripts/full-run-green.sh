#!/usr/bin/env bash
# full-run-green.sh
#
# May the next release go on, as far as the full mutation run after the last
# X.Y.0 says (TST-002)? release.yml starts mutation.yml on the tag of X.Y.0 for
# every mutant once that release is published. This reads the newest full run (a
# workflow_dispatch of mutation.yml) on a commit from that tag up to HEAD: it
# must have concluded success. A red, cancelled, unfinished or missing one is a
# refusal. The way on is to repair the tests on main and to run
# "gh workflow run mutation.yml --ref main" until it is green.
#
# A release whose own release.yml ran mutation.yml judged every mutant before it
# was published (up to 2.25.x) and needs no run after it.
#
# Runs in a checkout with the tags and the history of HEAD. Needs GH_TOKEN
# (actions: read) and GH_REPO. Exit 0 go on, 1 refused, 2 a wrong call.
set -euo pipefail

if [[ $# -ne 0 || -z ${GH_REPO:-} ]]; then
  echo "usage: GH_REPO=owner/name full-run-green.sh" >&2
  exit 2
fi
refuse() {
  echo "::error::$1"
  exit 1
}

tags=$(git tag --merged HEAD --list 'v*.0' --sort=-v:refname) || refuse "the release tags could not be read"
last=$(sed -nE '/^v[0-9]+\.[0-9]+\.0$/{p;q;}' <<<"$tags")
[[ -n $last ]] || refuse "HEAD has no tag vX.Y.0: a checkout without its tags and history"

commits=$(git rev-list "$last^{commit}..HEAD") || refuse "the commits since $last could not be read"
commits+=$'\n'$(git rev-parse "$last^{commit}") || refuse "the commit of $last could not be read"
runs=$(gh api --paginate "repos/$GH_REPO/actions/workflows/mutation.yml/runs?event=workflow_dispatch&per_page=100" \
  --jq '.workflow_runs[] | "\(.created_at) \(.head_sha) \(.status) \(.conclusion // "none") \(.html_url)"') || refuse "the runs of mutation.yml could not be read"
newest=$(awk 'NR == FNR { if ($1 != "") since[$1] = 1; next } ($2 in since) && $1 > at { at = $1; line = $0 } END { print line }' <(echo "$commits") <(echo "$runs"))
if [[ -n $newest ]]; then
  read -r _ _ status conclusion url <<<"$newest"
  if [[ "$status $conclusion" != "completed success" ]]; then
    refuse "the newest full mutation run since $last is $status, $conclusion ($url): once it is green, re-run this job; when it is red, repair the tests on main and run 'gh workflow run mutation.yml --ref main'"
  fi
  echo "the newest full mutation run since $last passed ($url)"
  exit 0
fi

own=$(git show "$last:.github/workflows/release.yml") || refuse "release.yml of $last could not be read"
if grep -qE '^ +uses: \./\.github/workflows/mutation\.yml$' <<<"$own"; then
  echo "$last judged every mutant before it was published"
  exit 0
fi
refuse "$last has no full mutation run: start it with 'gh workflow run mutation.yml --ref $last'"
