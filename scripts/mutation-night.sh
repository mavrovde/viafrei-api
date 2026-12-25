#!/usr/bin/env bash
# mutation-night.sh needed | report | clear: the questions of the nightly run of every mutant (mutation-nightly.yml).
#
#   needed   prints run=true or run=false. A run by hand is always needed. The one by schedule is not when a run of the
#            same workflow on this very commit passed already: main has not changed since. An answer GitHub does not
#            give is run=true, so a night is never left out by mistake.
#   report   the run is red (the gate of mutation.yml refused, or a job did not finish or was cancelled): writes into the open issue TITLE that this
#            workflow opened, or opens it, for ASSIGNEE and in the milestone with the number MILESTONE (without it when GitHub
#            refuses it). The text names the jobs that did not pass and holds the head of the report REPORT, when that file is there.
#   clear    a release asks, and it waits for no run. It refuses
#              - when the newest completed run of this workflow on main is older than NIGHT_MAX_AGE_HOURS (48), or there
#                is none, as before the first night: start one by hand, gh workflow run mutation-nightly.yml --ref main;
#              - when that run did not succeed and its job REPORT_JOB did not either, so no issue tells of it;
#              - while the issue is open, with its number, for the gate refused or a mutant was not judged. Close it
#                with its repair, then start the refused job again: no second run of every mutant is needed;
#              - when GitHub does not give one of these answers.
#            A night that found main unchanged since a green run ends green (needed), and counts as one.
#
# Needs GH_REPO, GH_TOKEN (needed: actions: read; report: that and
# issues: write; clear: actions: read and issues: read), GITHUB_EVENT_NAME, GITHUB_SHA and,
# for report, GITHUB_RUN_ID and GITHUB_SERVER_URL. GH_BIN names another gh (the self-test, mutation-night.test.sh).
# Exit 0 done, 1 GitHub refused the report or the release may not go on, 2 a wrong call.
set -euo pipefail

GH=${GH_BIN:-gh}
TITLE='The nightly mutation run is red'
WORKFLOW=mutation-nightly.yml
REPORT_JOB='Report a red night' # the name of the workflow's job that runs report (mutation-night.test.sh compares them)
NIGHT_MAX_AGE_HOURS=${NIGHT_MAX_AGE_HOURS:-48} # one night may be missed, two may not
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

refuse() { echo "::error::$*"; exit 1; }

clear() {
  local again="Start one by hand, gh workflow run $WORKFLOW --ref main, and when it has ended start this job again"
  local newest id conclusion created hours reported issue
  [[ $NIGHT_MAX_AGE_HOURS =~ ^[1-9][0-9]{0,3}$ ]] || { echo "NIGHT_MAX_AGE_HOURS is a number of hours, not '$NIGHT_MAX_AGE_HOURS'" >&2; exit 2; }
  # The run before the issue: a night that ends red in between has opened its issue by then. Only a night of this
  # repository counts: a pull request from a fork's own main is listed under branch=main too.
  newest=$("$GH" api "repos/$GH_REPO/actions/workflows/$WORKFLOW/runs?branch=main&status=completed&per_page=100" \
    --jq 'if (.workflow_runs | type) != "array" then "unreadable" else [.workflow_runs[] | select(.event == "schedule" or .event == "workflow_dispatch")] | if . == [] then "none" else .[0] | "\(.id) \(.conclusion) \(.created_at | fromdateiso8601)" end end') || newest=unreadable
  [[ $newest != none ]] || refuse "every mutant has never been judged on main: $WORKFLOW has no completed run there, so nobody knows what the mutants say of main. $again"
  [[ $newest =~ ^[0-9]+\ [a-z_]+\ [0-9]+$ ]] || refuse "the newest run of $WORKFLOW on main could not be read, so nobody knows what the mutants say of main: no release goes on; start this job again"
  read -r id conclusion created <<<"$newest"
  hours=$((($(date +%s) - created) / 3600))
  [[ $hours -lt $NIGHT_MAX_AGE_HOURS ]] || refuse "the newest completed run of $WORKFLOW on main is $hours hours old, and the limit is $NIGHT_MAX_AGE_HOURS: the nights do not run. $again (${GITHUB_SERVER_URL:-https://github.com}/$GH_REPO/actions/runs/$id)"
  if [[ $conclusion != success ]]; then
    reported=$("$GH" api --paginate "repos/$GH_REPO/actions/runs/$id/jobs?per_page=100" --jq ".jobs[] | select(.name == \"$REPORT_JOB\") | .conclusion") \
      || refuse "the jobs of the red run $id of $WORKFLOW could not be read: no release goes on; start this job again"
    [[ $reported == success ]] || refuse "the newest run of $WORKFLOW on main ended '$conclusion' and no issue tells of it (its job \"$REPORT_JOB\" ended '${reported:-not at all}'), so nobody knows what the mutants say of main. $again (${GITHUB_SERVER_URL:-https://github.com}/$GH_REPO/actions/runs/$id)"
  fi
  issue=$(open_issue) || refuse "the open issues of $GH_REPO could not be read, so nobody knows what the mutants say of main: no release goes on; start this job again"
  [[ -z $issue ]] || refuse "issue #$issue is open, \"$TITLE\": a release does not go out over a red night. Repair the test on main, close the issue, then start this job again (${GITHUB_SERVER_URL:-https://github.com}/$GH_REPO/issues/$issue)"
  echo "the newest run of every mutant on main is $hours hours old and ended '$conclusion', and no issue of a red one is open"
}

report() {
  local run=${GITHUB_RUN_ID:-} jobs issue body text
  local -a args
  [[ $run =~ ^[0-9]+$ ]] || { echo "report needs GITHUB_RUN_ID" >&2; exit 2; }
  jobs=$("$GH" api --paginate "repos/$GH_REPO/actions/runs/$run/jobs?per_page=100" \
    --jq '.jobs[] | select(.conclusion != null and .conclusion != "success" and .conclusion != "skipped") | "- \(.name): \(.conclusion)"') || jobs="- the jobs could not be read"
  body="The run of every mutant on commit $GITHUB_SHA is red: the gate refused (a mutant survived, or too few were killed: mutation.yml), or a job did not finish.

${GITHUB_SERVER_URL:-https://github.com}/$GH_REPO/actions/runs/$run

Jobs that did not pass:
${jobs:-- none is named}

A mutant that survives is a weak test: repair the test on main. The next night runs every mutant again; by hand: \`gh workflow run $WORKFLOW --ref main\`."
  if [[ -s ${REPORT:-} ]]; then
    text=$(head -n 60 "$REPORT") # cut by bash: a second head would end the first one's write, and pipefail the script
    body+="

The head of the report:

${text:0:20000}"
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
