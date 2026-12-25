#!/usr/bin/env bash
# mutation-night.sh needed | report | clear: the questions of the nightly run of every mutant (mutation-nightly.yml).
#
#   needed   prints run=true or run=false. A run by hand is always needed. The one by schedule is not when a run of the
#            same workflow on this very commit passed already: main has not changed since. An answer GitHub does not
#            give is run=true, so a night is never left out by mistake.
#   report   the run is red (a mutant survived, or a job did not finish): writes into the open issue TITLE that this
#            workflow opened, or opens it, for ASSIGNEE and in the milestone with the number MILESTONE (without it when GitHub
#            refuses it). The text names the jobs that did not pass and holds the head of the report REPORT, when that file is there.
#   clear    a release asks: refuses, with its number, while that issue is open, for a mutant is known to survive or was
#            not judged. Close the issue with its repair, then start the refused job again. It waits for no run. An
#            answer GitHub does not give is a refusal too.
#
# Needs GH_REPO, GH_TOKEN (needed: actions: read; report: that and
# issues: write; clear: issues: read), GITHUB_EVENT_NAME, GITHUB_SHA and,
# for report, GITHUB_RUN_ID and GITHUB_SERVER_URL. GH_BIN names another gh (the self-test, mutation-night.test.sh).
# Exit 0 done, 1 GitHub refused the report or the release may not go on, 2 a wrong call.
set -euo pipefail

GH=${GH_BIN:-gh}
TITLE='The nightly mutation run is red'
WORKFLOW=mutation-nightly.yml
[[ ${GH_REPO:-} =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ && ${GITHUB_SHA:-} =~ ^[0-9a-f]{40}$ && $# -eq 1 ]] || { echo "usage: GH_REPO=owner/name GITHUB_SHA=<commit> $0 needed|report|clear" >&2; exit 2; }

needed() {
  local green
  if [[ ${GITHUB_EVENT_NAME:-} != schedule ]]; then echo "run=true"; return; fi
  if ! green=$("$GH" api "repos/$GH_REPO/actions/workflows/$WORKFLOW/runs?head_sha=$GITHUB_SHA&status=success&per_page=1" --jq '.total_count') || [[ ! $green =~ ^[0-9]+$ ]]; then
    echo "::warning::the runs of $WORKFLOW could not be read: the mutants are run" >&2
    green=0
  fi
  if [[ $green -gt 0 ]]; then
    echo "no commit since the last green run of every mutant ($GITHUB_SHA): nothing to run" >&2
    echo "run=false"
  else
    echo "run=true"
  fi
}

# The number of the open issue, or nothing. Only one this workflow opened: anybody can open one with the same title.
open_issue() {
  local found
  found=$("$GH" api --paginate "repos/$GH_REPO/issues?state=open&creator=github-actions%5Bbot%5D&per_page=100" \
    --jq ".[] | select(.pull_request == null and .title == \"$TITLE\") | .number") || return 1
  found=${found%%$'\n'*}
  [[ $found =~ ^[0-9]*$ ]] || return 1
  echo "$found"
}

clear() {
  local issue
  issue=$(open_issue) || { echo "::error::the open issues of $GH_REPO could not be read, so nobody knows whether a mutant survives: no release goes on; start this job again"; exit 1; }
  [[ -z $issue ]] || { echo "::error::issue #$issue is open, \"$TITLE\": a release does not go out over a known survivor. Repair the test on main, close the issue, then start this job again (${GITHUB_SERVER_URL:-https://github.com}/$GH_REPO/issues/$issue)"; exit 1; }
  echo "no nightly mutation run is known to be red"
}

report() {
  local run=${GITHUB_RUN_ID:-} jobs issue body
  local -a args
  [[ $run =~ ^[0-9]+$ ]] || { echo "report needs GITHUB_RUN_ID" >&2; exit 2; }
  jobs=$("$GH" api --paginate "repos/$GH_REPO/actions/runs/$run/jobs?per_page=100" \
    --jq '.jobs[] | select(.conclusion != null and .conclusion != "success" and .conclusion != "skipped") | "- \(.name): \(.conclusion)"') || jobs="- the jobs could not be read"
  body="The run of every mutant on commit $GITHUB_SHA is red: a mutant survived, or a job did not finish.

${GITHUB_SERVER_URL:-https://github.com}/$GH_REPO/actions/runs/$run

Jobs that did not pass:
${jobs:-- none is named}

A mutant that survives is a weak test: repair the test on main. The next night runs every mutant again; by hand: \`gh workflow run $WORKFLOW --ref main\`."
  if [[ -s ${REPORT:-} ]]; then
    body+="

The head of the report:

$(head -n 60 "$REPORT" | head -c 20000)"
  fi
  issue=$(open_issue) || { echo "::error::the open issues could not be read"; exit 1; }
  if [[ -n $issue ]]; then
    "$GH" api "repos/$GH_REPO/issues/$issue/comments" -f "body=$body" --jq '.html_url' || { echo "::error::issue $issue could not be commented"; exit 1; }
    return
  fi
  args=(-f "title=$TITLE" -f "body=$body")
  if [[ -n ${ASSIGNEE:-} ]]; then args+=(-f "assignees[]=$ASSIGNEE"); fi
  if [[ ${MILESTONE:-} =~ ^[0-9]+$ ]] && "$GH" api "repos/$GH_REPO/issues" "${args[@]}" -F "milestone=$MILESTONE" --jq '.html_url'; then return; fi
  "$GH" api "repos/$GH_REPO/issues" "${args[@]}" --jq '.html_url' || { echo "::error::the issue could not be opened"; exit 1; }
}

case $1 in
  needed) needed ;;
  report) report ;;
  clear) clear ;;
  *) echo "usage: $0 needed|report|clear" >&2; exit 2 ;;
esac
