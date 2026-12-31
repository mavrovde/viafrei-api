#!/usr/bin/env bash
# night.sh plan PART... | collect DIR PART... | since PART | report | clear | try COMMAND...
#
# The one mechanism of every night workflow
# (.github/workflows/*-nightly.yml): what a night runs, what becomes of a red one, and what a release asks of it.
#
#   plan     which parts this run runs, as GitHub output lines: run (true or false), parts (a JSON list), from (the commit
#            of the run it repeats, or empty).
#              - by schedule: every part, or none when the newest completed run on main passed and every part of it was
#                judged on this very commit: a repeat counts only when each run it repeats was on this commit too. An
#                answer GitHub does not give is a run, so a night is never left out by mistake;
#              - by hand: every part;
#              - by hand with REPEAT, the id of a red run: the parts that did not pass there, on the commit of now. When
#                each of them did, and the run is red all the same, every part. REPEAT is the newest completed run on main,
#                red, and no older than NIGHT_MAX_AGE_HOURS; anything else is refused. So is a repeat on a commit where a
#                job found something: a finding is repaired, not repeated away. What was cut may be repeated there. A whole
#                night by hand, or GitHub's own re-run of the red run, judges anew on any commit: neither is refused.
#            A part is a job whose name ends in ": PART". The runs a repeat repeats are followed (their titles name them),
#            so what passed in the first night still counts in the second repeat.
#   collect  for a job that judges the parts together: the artifact night-PART of each part into DIR/night-PART, of a part
#            this run runs (PARTS is plan's list) from this run, of any other from the run it passed in. A part of this run
#            that did not pass and left nothing is a warning, for its own job is red; what a passed part left and GitHub
#            does not give is a refusal.
#            Not actions/download-artifact: it leaves the folder's name out when it finds a single artifact, as in the
#            repeat of a single part.
#   since    the commit on which PART passed last, on main: what changed after it no night has judged yet. Nothing when it
#            never did. A run without any part is a night that found nothing new, or one from before parts had names, and
#            counts when it is green.
#   report   the last job of a run on main. RESULTS names the other jobs and how they ended, RUN is plan's run.
#              - green: the open issue of this workflow, if there is one, is closed;
#              - red, and no job found anything: each that did not pass was cut by its time limit or its machine broke
#                (BROKEN below). The run repeats those parts once by itself, by starting this workflow with REPEAT;
#              - red otherwise, cancelled by hand, or in a run that is a repeat: one issue, or a comment in the open one,
#                with the jobs, the head of the report (artifact REPORT_ARTIFACT, file REPORT_FILE) and the command that
#                repeats the parts. Exit 1.
#   clear    a release asks. It goes out when it is ready, and the nights are its insurance: only a FAULT a night found and
#            nobody is seen to have repaired stops it (exit 1). For every night workflow of this checkout the completed runs
#            on main are asked, the newest first, up to the first that says something: a green one is enough, one with a
#            finding stops the release until its repeat, or a night, is green, however old it is. A run that was cut,
#            cancelled or lost its machine says nothing, so the one before it is asked. That no run says anything, that the
#            last green one is older than NIGHT_MAX_AGE_HOURS (48), and that GitHub's answer cannot be read are notices,
#            in the job's summary too, and the release goes on. A run that is run again (GitHub's own "Re-run") is judged by
#            the attempt before until it has ended.
#   try      runs a check whose exit 2 says "could not check" (no score, no report, no answer), which is no finding: it is
#            passed on as the output unchecked=true, for the step "The check could be made" behind it to fail. The job is
#            red and repeated once. Every other exit code is the check's own.
# A repeat that plan refused judged nothing: it is passed over wherever the newest run is asked for.
#
# Needs GH_REPO, GH_TOKEN (plan, collect, since and clear: actions: read; report: actions: write, checks: read and issues: write), GITHUB_SHA and,
# but for clear, GITHUB_WORKFLOW, GITHUB_WORKFLOW_REF, GITHUB_EVENT_NAME, GITHUB_RUN_ID. GH_BIN names another gh and
# NIGHT_WORKFLOWS another directory (the self-test, night.test.sh); NIGHT_POLL_S is the pause between two questions for a
# run GitHub lists late.
# Exit 0 done, 1 refused or, of report, a red night, 2 a wrong call.
set -euo pipefail

GH=${GH_BIN:-gh}
NIGHT_MAX_AGE_HOURS=${NIGHT_MAX_AGE_HOURS:-48}
WORKFLOWS=${NIGHT_WORKFLOWS:-$(cd "$(dirname "$0")/.." && pwd)/.github/workflows}
REPEAT=${REPEAT:-}
SERVER=${GITHUB_SERVER_URL:-https://github.com}
PLAN_JOB='What this night runs' # the job that runs plan, and the step of report: every night workflow names them so
REPORT_STEP='Close the issue of a green night, repeat what was cut, report what is red'
# The failed steps that say nothing about the code: the runner, an action, a pull of an image, an upload to code scanning,
# this script's own, a helper ("Prepare ..."), a check that could not be made (try), and the guard of a job that only
# repeats that another one did not pass. A job that did not pass without
# any failed step was cut or lost its machine. Every other failed step is a finding. GitHub calls an unnamed command
# "Run <its first line>", which can look like an action: in a night workflow every command has a name.
BROKEN="^(Set up job\$|Set up runner\$|Initialize containers\$|Complete job\$|Post |Run [A-Za-z0-9_.-]+/|Pull |Prepare |Upload SARIF |The check could be made\$|Every needed job passed\$|The parts of this night\$|$REPORT_STEP\$)"
A_NIGHT='^[0-9]+ [a-z_]+ -?[0-9]+ [0-9a-f]{40} (true|false) [0-9]+$' # a line of nights
usage="usage: GH_REPO=owner/name GITHUB_SHA=<commit> $0 COMMAND
  plan PART... | collect DIR PART... | since PART | report | clear | try COMMAND..."
wrong() { echo "$usage" >&2; exit 2; }
refuse() { echo "::error::$*"; exit 1; }
if [[ ${1:-} == try ]]; then
  shift
  [[ $# -ge 1 ]] || wrong
  code=0
  "$@" || code=$?
  [[ $code -eq 2 ]] || exit "$code"
  echo "::warning::the check could not be made (exit 2): $*"
  echo "unchecked=true" >> "${GITHUB_OUTPUT:-/dev/null}"
  exit 0
fi
[[ ${GH_REPO:-} =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ && ${GITHUB_SHA:-} =~ ^[0-9a-f]{40}$ && $# -ge 1 ]] || wrong
[[ $NIGHT_MAX_AGE_HOURS =~ ^[1-9][0-9]{0,3}$ ]] || { echo "NIGHT_MAX_AGE_HOURS is a number of hours, not '$NIGHT_MAX_AGE_HOURS'" >&2; exit 2; }
[[ -z $REPEAT || $REPEAT =~ ^[0-9]+$ ]] || { echo "REPEAT is the id of a run, not '$REPEAT'" >&2; exit 2; }
if [[ $1 != clear ]]; then
  WORKFLOW=${GITHUB_WORKFLOW_REF:-}
  WORKFLOW=${WORKFLOW%%@*}
  WORKFLOW=${WORKFLOW##*/}
  [[ $WORKFLOW == *-nightly.yml && -n ${GITHUB_WORKFLOW:-} && ${GITHUB_RUN_ID:-} =~ ^[0-9]+$ ]] || { echo "$1 runs in a night workflow: GITHUB_WORKFLOW_REF, GITHUB_WORKFLOW and GITHUB_RUN_ID name it" >&2; exit 2; }
  TITLE="The night is red: $GITHUB_WORKFLOW"
fi

# nights WORKFLOW [FILTER]: "id conclusion hours sha again attempt" of its runs on main, the newest first, or none; again
# says whether the run repeats another, and the conclusion of one that has not ended is "running". FILTER narrows the
# question, such as status=completed&. Only a night of this repository counts: a pull request from a fork's own main is listed
# under branch=main too.
nights() {
  local workflow=$1 filter=${2:-}
  "$GH" api "repos/$GH_REPO/actions/workflows/$workflow/runs?branch=main&${filter}per_page=100" \
    --jq 'if (.workflow_runs | type) != "array" then "unreadable" else [.workflow_runs[] | select(.event == "schedule" or .event == "workflow_dispatch")] | if . == [] then "none" else .[] | "\(.id) \(if (.status // "completed") == "completed" then .conclusion else "running" end) \((now - (.created_at | fromdateiso8601)) / 3600 | floor) \(.head_sha) \((.display_title // "") | test(" repeats run [0-9]+$")) \(.run_attempt // 1)" end end'
}

# newest WORKFLOW: "id conclusion hours sha" of the newest of them that judged anything, or none.
newest() {
  local got id conclusion hours sha again attempt planned
  got=$(nights "$1" "status=completed&") || return 1
  while read -r id conclusion hours sha again attempt; do
    [[ $id != none ]] || break
    [[ "$id $conclusion $hours $sha $again $attempt" =~ $A_NIGHT ]] || return 1
    if [[ $again == true && $conclusion != success ]]; then
      planned=$("$GH" api --paginate "repos/$GH_REPO/actions/runs/$id/jobs?per_page=100" --jq ".jobs[] | select(.name == \"$PLAN_JOB\") | .conclusion") || return 1
      if [[ $planned != success ]]; then echo "run $id is a repeat that was refused: passed over" >&2; continue; fi
    fi
    echo "$id $conclusion $hours $sha"
    return
  done <<<"$got"
  echo none
}

# chain RUN: "RUN SHA" of it and of each run it repeats, the newest first (their titles name them).
chain() {
  local run=$1 got n
  for n in 1 2 3 4 5 6 7 8 9 10; do
    got=$("$GH" api "repos/$GH_REPO/actions/runs/$run" --jq '"\(.head_sha) \(.display_title)"') || return 1
    [[ $got =~ ^[0-9a-f]{40}\  ]] || return 1
    echo "$run ${got%% *}"
    [[ $got =~ \ repeats\ run\ ([0-9]+)$ ]] || return 0
    run=${BASH_REMATCH[1]}
  done
  echo "a repeat of a repeat, $n deep: start a whole night" >&2
  return 1
}

# passed RUN: "PART RUN" of each part that passed in RUN or in a run it repeats, the newest first.
passed() {
  local runs run
  runs=$(chain "$1") || return 1
  while read -r run _; do
    "$GH" api --paginate "repos/$GH_REPO/actions/runs/$run/jobs?per_page=100" \
      --jq ".jobs[] | select(.conclusion == \"success\") | .name | capture(\": (?<part>[A-Za-z0-9_-]+)\$\") | \"\(.part) $run\"" || return 1
  done <<<"$runs"
}

# trouble RUN, or RUN/attempts/N: each job that did not pass, "broken NAME: CONCLUSION" or "finding NAME: CONCLUSION (its failed steps)".
trouble() {
  # shellcheck disable=SC2016 # a jq program
  BROKEN=$BROKEN "$GH" api --paginate "repos/$GH_REPO/actions/runs/$1/jobs?per_page=100" \
    --jq '.jobs[] | select(.conclusion != null and .conclusion != "success" and .conclusion != "skipped")
      | [.steps[]? | select(.conclusion == "failure") | .name] as $failed
      | (if all($failed[]; test(env.BROKEN)) then "broken " else "finding " end) + .name + ": " + .conclusion
        + (if $failed == [] then "" else " (" + ($failed | join(", ")) + ")" end)'
}

# by_hand: did somebody cancel this run? GitHub says so beside each job it stopped, and of a job that ran out of time that.
by_hand() {
  local ids id said
  ids=$("$GH" api --paginate "repos/$GH_REPO/actions/runs/$GITHUB_RUN_ID/jobs?per_page=100" --jq '.jobs[] | select(.conclusion == "cancelled") | .id') || return 1
  for id in $ids; do
    said=$("$GH" api "repos/$GH_REPO/check-runs/$id/annotations" --jq '.[].message') || continue
    if grep -qE '^The run was cancell?ed by @' <<<"$said"; then return 0; fi
  done
  return 1
}

list() { jq -nc '$ARGS.positional' --args "$@"; }

plan() {
  local part got id conclusion hours sha before runs run on found n here
  local -a parts=()
  [[ $# -ge 1 ]] || wrong
  for part in "$@"; do [[ $part =~ ^[A-Za-z0-9_-]+$ ]] || { echo "a part is letters, digits, _ and -, not '$part'" >&2; exit 2; }; done
  if [[ -n $REPEAT ]]; then
    for n in 1 2 3 4 5 6; do
      got=$(newest "$WORKFLOW") || refuse "the runs of $WORKFLOW could not be read: start the repeat again" >&2
      read -r id conclusion hours sha <<<"$got"
      # The run that starts its own repeat has just ended, and GitHub may list it as completed a little later.
      [[ $n -lt 6 && ( $id == none || $id -lt $REPEAT ) ]] || break
      sleep "${NIGHT_POLL_S:-10}"
    done
    [[ $id == "$REPEAT" ]] || refuse "run $REPEAT is not the newest completed run of $WORKFLOW on main ($id is): only that one is repeated" >&2
    [[ $conclusion != success ]] || refuse "run $REPEAT is green: there is nothing to repeat" >&2
    [[ $hours -lt $NIGHT_MAX_AGE_HOURS ]] || refuse "run $REPEAT is $hours hours old, and the limit is $NIGHT_MAX_AGE_HOURS: start a whole night, gh workflow run $WORKFLOW --ref main" >&2
    runs=$(chain "$REPEAT") || refuse "run $REPEAT and what it repeats could not be read: start the repeat again" >&2
    while read -r run on; do
      [[ $on == "$GITHUB_SHA" ]] || continue
      found=$(trouble "$run") || refuse "the jobs of run $run could not be read: start the repeat again" >&2
      if grep '^finding ' <<<"$found" >&2; then refuse "run $run found that on this very commit: repair it on main and repeat then" >&2; fi
    done <<<"$runs"
    before=$(passed "$REPEAT") || refuse "the jobs of run $REPEAT could not be read: start the repeat again" >&2
    for part in "$@"; do grep -q "^$part " <<<"$before" || parts+=("$part"); done
    if [[ ${#parts[@]} -eq 0 ]]; then
      echo "each part of run $REPEAT passed, what judges them together did not: every part" >&2
      parts=("$@")
    fi
    echo "run $REPEAT repeated: ${parts[*]}" >&2
    printf 'run=true\nparts=%s\nfrom=%s\n' "$(list "${parts[@]}")" "$sha"
    return
  fi
  if [[ ${GITHUB_EVENT_NAME:-} == schedule ]]; then
    if ! got=$(newest "$WORKFLOW"); then
      echo "::warning::the runs of $WORKFLOW could not be read: the night runs" >&2
    else
      read -r id conclusion _ <<<"$got"
      here=false
      if [[ $conclusion == success ]] && runs=$(chain "$id"); then
        here=true
        while read -r _ on; do [[ $on == "$GITHUB_SHA" ]] || here=false; done <<<"$runs"
      fi
      if [[ $here == true ]]; then
        echo "no commit since the last green night ($GITHUB_SHA, run $id): nothing to run" >&2
        printf 'run=false\nparts=[]\nfrom=\n'
        return
      fi
    fi
  fi
  printf 'run=true\nparts=%s\nfrom=\n' "$(list "$@")"
}

collect() {
  local dir=${1:-} part before="" run own n got
  [[ -n $dir && $# -ge 2 && -n ${PARTS:-} ]] || { echo "collect needs a directory, the parts, and PARTS, the list of this run" >&2; exit 2; }
  shift
  if [[ -n $REPEAT ]]; then before=$(passed "$REPEAT") || refuse "the jobs of run $REPEAT could not be read: start this job again"; fi
  own=$("$GH" api --paginate "repos/$GH_REPO/actions/runs/$GITHUB_RUN_ID/jobs?per_page=100" --jq '.jobs[] | select(.conclusion == "success") | .name') || refuse "the jobs of this run could not be read: start this job again"
  for part in "$@"; do
    if jq -e --arg p "$part" 'index($p) != null' <<<"$PARTS" >/dev/null; then
      got=false
      for n in 1 2 3; do
        if "$GH" run download "$GITHUB_RUN_ID" -R "$GH_REPO" -n "night-$part" -D "$dir/night-$part"; then got=true; break; fi
        [[ $n -eq 3 ]] || sleep "${NIGHT_POLL_S:-10}"
      done
      [[ $got == false ]] || continue
      ! grep -q ": $part\$" <<<"$own" || refuse "the part $part passed here and GitHub does not give what it left: start this job again"
      echo "::warning::the part $part did not pass and left nothing"
      continue
    fi
    run=$(awk -v p="$part" '$1 == p && !seen++ { print $2 }' <<<"$before")
    [[ -n $run ]] || refuse "the part $part did not run here and passed in no run that this one repeats"
    "$GH" run download "$run" -R "$GH_REPO" -n "night-$part" -D "$dir/night-$part" || refuse "what the part $part left in run $run could not be read: start a whole night"
    echo "$part: kept from run $run"
  done
}

since() {
  local part=${1:-} runs id conclusion sha names
  [[ $# -eq 1 && $part =~ ^[A-Za-z0-9_-]+$ ]] || wrong
  runs=$("$GH" api "repos/$GH_REPO/actions/workflows/$WORKFLOW/runs?branch=main&status=completed&per_page=100" \
    --jq 'if (.workflow_runs | type) != "array" then "unreadable" else .workflow_runs[] | select(.event == "schedule" or .event == "workflow_dispatch") | "\(.id) \(.conclusion) \(.head_sha)" end') || refuse "the runs of $WORKFLOW could not be read: start this job again" >&2
  while read -r id conclusion sha; do
    [[ -n $id ]] || break
    [[ "$id $conclusion $sha" =~ ^[0-9]+\ [a-z_]+\ [0-9a-f]{40}$ ]] || refuse "the runs of $WORKFLOW could not be read: start this job again" >&2
    # shellcheck disable=SC2016 # a jq program
    names=$("$GH" api --paginate "repos/$GH_REPO/actions/runs/$id/jobs?per_page=100" \
      --jq '.jobs[] | select(.conclusion != "skipped") | .conclusion as $c | .name | capture(": (?<part>[A-Za-z0-9_-]+)$") | "\($c) \(.part)"') || refuse "the jobs of run $id could not be read: start this job again" >&2
    if grep -qxF "success $part" <<<"$names" || [[ $conclusion == success && -z $names ]]; then echo "$sha"; return; fi
  done <<<"$runs"
  echo "the part $part never passed on main" >&2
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

report() {
  local red=0 r jobs issue body text dir got id conclusion again=$GITHUB_RUN_ID refused="" stopped="" link="$SERVER/$GH_REPO/actions/runs/$GITHUB_RUN_ID"
  local -a args
  [[ -n ${RESULTS:-} ]] || { echo "report needs RESULTS, job=result of each other job" >&2; exit 2; }
  for r in $RESULTS; do
    case ${r#*=} in
      success) ;;
      skipped) [[ ${RUN:-} == false || -n $REPEAT ]] || red=1 ;; # a repeat leaves out what passed
      *) red=1 ;;
    esac
  done
  if [[ $red -eq 0 ]]; then
    issue=$(open_issue) || refuse "the open issues could not be read"
    if [[ -n $issue ]]; then
      "$GH" api "repos/$GH_REPO/issues/$issue/comments" -f "body=Green again on $GITHUB_SHA: $link" --jq '.html_url' || refuse "issue $issue could not be commented"
      "$GH" api -X PATCH "repos/$GH_REPO/issues/$issue" -f state=closed --jq '.html_url' || refuse "issue $issue could not be closed"
    fi
    echo "the night is green"
    return
  fi
  jobs=$(trouble "$GITHUB_RUN_ID") || jobs=""
  if [[ -n $REPEAT && " $RESULTS " =~ \ question=(failure|cancelled)\  ]]; then
    # plan refused the repeat, so what counts is still the run before it.
    got=$(newest "$WORKFLOW") || got=none
    read -r id conclusion _ <<<"$got"
    [[ ${conclusion:-} != success ]] || refuse "this repeat was refused and judged nothing; the night is green (run $id)"
    [[ $id == none ]] || again=$id
    refused="The repeat of run $REPEAT was refused and judged nothing; the job \"$PLAN_JOB\" says why.

"
  elif [[ -n $jobs && -z $REPEAT ]] && ! grep -q '^finding ' <<<"$jobs"; then
    echo "$jobs"
    if by_hand; then
      stopped="The run was cancelled by hand.

"
    elif "$GH" workflow run "$WORKFLOW" -R "$GH_REPO" --ref main -f "repeat=$GITHUB_RUN_ID"; then
      echo "::warning::no job found anything: each was cut or lost its machine. These parts are repeated once, by a run of their own"
      return
    else
      echo "::warning::the repeat could not be started, so an issue says it"
    fi
  fi
  body="The night of commit $GITHUB_SHA is red. A finding stops every release until its repeat is green; what was only cut stops none.

$link

$refused${stopped}Jobs that did not pass (\"broken\": cut by the time limit, or the machine; \"finding\": a check said no):
${jobs:-the jobs could not be read}

Repair a finding on main, then run the red parts again there (a green one closes this issue). On the commit
of the finding a repeat is refused; what was only cut may be repeated on the same commit:
\`gh workflow run $WORKFLOW --ref main -f repeat=$again\`"
  if [[ -n ${REPORT_ARTIFACT:-} ]]; then
    dir=$(mktemp -d)
    if "$GH" run download "$GITHUB_RUN_ID" -R "$GH_REPO" -n "$REPORT_ARTIFACT" -D "$dir" && [[ -s $dir/${REPORT_FILE:-} ]]; then
      text=$(head -n 60 "$dir/$REPORT_FILE") # cut by bash: a second head would end the first one's write, and pipefail the script
      body+="

The head of the report:

${text:0:20000}"
    fi
    rm -rf "$dir"
  fi
  issue=$(open_issue) || refuse "the open issues could not be read"
  if [[ -n $issue ]]; then
    "$GH" api "repos/$GH_REPO/issues/$issue/comments" -f "body=$body" --jq '.html_url' || refuse "issue $issue could not be commented"
    refuse "the night is red: issue $issue"
  fi
  args=(-f "title=$TITLE" -f "body=$body")
  if [[ -n ${ASSIGNEE:-} ]]; then args+=(-f "assignees[]=$ASSIGNEE"); fi
  if [[ ${MILESTONE:-} =~ ^[0-9]+$ ]] && "$GH" api "repos/$GH_REPO/issues" "${args[@]}" -F "milestone=$MILESTONE" --jq '.html_url'; then refuse "the night is red"; fi
  "$GH" api "repos/$GH_REPO/issues" "${args[@]}" --jq '.html_url' || refuse "the issue could not be opened"
  refuse "the night is red"
}

# tell KIND TEXT: a notice or an error of clear, in the log and in the summary of the job.
tell() {
  local kind=$1 text=$2
  echo "::$kind::$text"
  if [[ -n ${GITHUB_STEP_SUMMARY:-} ]]; then echo "- $text" >> "$GITHUB_STEP_SUMMARY"; fi
}

# way WORKFLOW: how the red parts are repeated: the newest run that judged anything is the one plan accepts.
way() {
  local name=$1 got id conclusion hours whole
  whole="gh workflow run $name --ref main"
  got=$(newest "$name") || got=none
  read -r id conclusion hours _ <<<"$got"
  if [[ $id == none || $conclusion == success ]]; then echo "$whole"
  elif [[ $hours -ge $NIGHT_MAX_AGE_HOURS ]]; then echo "$whole (the newest run is $hours hours old, too old to be repeated)"
  else echo "$whole -f repeat=$id"; fi
}

# judged WORKFLOW: does what its nights say let a release go on? 1 when a fault is open.
judged() {
  local name=$1 got id conclusion hours sha again attempt run found link repair unread="so nobody knows what the night says. The release goes on"
  got=$(nights "$name") || { tell notice "The runs of $name on main could not be read, $unread"; return 0; }
  while read -r id conclusion hours sha again attempt; do
    [[ $id != none ]] || break
    [[ "$id $conclusion $hours $sha $again $attempt" =~ $A_NIGHT ]] || { tell notice "The runs of $name on main could not be read, $unread"; return 0; }
    link="$SERVER/$GH_REPO/actions/runs/$id"
    run=$id
    repair=""
    if [[ $conclusion == running ]]; then
      if [[ $attempt -le 1 ]]; then echo "$name: run $id is still going ($link)"; continue; fi
      run="$id/attempts/$((attempt - 1))"
      conclusion=$("$GH" api "repos/$GH_REPO/actions/runs/$run" --jq '.conclusion // "none"') || conclusion=none
      if [[ $conclusion == none ]]; then tell notice "Run $id of $name is run again and the attempt before could not be read, $unread ($link)"; return 0; fi
      repair="wait for run $id, which is run again"
    fi
    if [[ $conclusion == success ]]; then
      if [[ $hours -lt $NIGHT_MAX_AGE_HOURS ]]; then echo "$name: green $hours hours ago"; return 0; fi
      tell notice "The last green night of $name is $hours hours old: the nights do not run as they should. The release goes on ($link)"
      return 0
    fi
    found=$(trouble "$run") || { tell notice "The jobs of run $id of $name could not be read, $unread ($link)"; return 0; }
    if grep '^finding ' <<<"$found"; then
      [[ -n $repair ]] || repair=$(way "$name")
      tell error "Run $id of $name found a fault, and no later one is green: no release goes out with a known fault. Repair it on main, then $repair, and when that is green start this job again ($link)"
      return 1
    fi
    echo "$name: run $id ended '$conclusion' and found nothing: cut, cancelled, without its machine, or a check that could not be made ($link)"
  done <<<"$got"
  tell notice "No night of $name has said anything on main yet. The release goes on"
}

clear() {
  local file failed=0
  for file in "$WORKFLOWS"/*-nightly.yml; do
    [[ -e $file ]] || { tell notice "$WORKFLOWS holds no night workflow. The release goes on"; return; }
    judged "${file##*/}" || failed=1
  done
  [[ $failed -eq 0 ]] || exit 1
  echo "no night has an open fault"
}

command=$1
shift
case $command in
  plan) plan "$@" ;;
  collect) collect "$@" ;;
  since) since "$@" ;;
  report | clear)
    [[ $# -eq 0 ]] || wrong
    "$command"
    ;;
  *) wrong ;;
esac
