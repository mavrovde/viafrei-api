#!/usr/bin/env bash
# night.test.sh: the self-test of scripts/night.sh, against a stand-in gh that answers from files through the script's own
# filters and writes its calls down. No network. The last line is the tally; exit 1 when a check failed.
# shellcheck disable=SC2181,SC2209,SC2319 # a check reads the status of the condition before it; FAIL=run names a kind of call
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
S=${NIGHT_SCRIPT:-$here/night.sh}
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pass=0; fail=0
check() { if [[ $2 -eq 0 ]]; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "  ✗ $1"; sed 's/^/      /' "$T/out" "$T/err" | head -n 12; fi; }
# FAIL names the kinds of call that fail: runs, jobs, run, issues, write, milestone, start, download, notes.
cat > "$T/gh" <<'G'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$T/calls"
no() { [[ " ${FAIL:-} " != *" $1 "* ]] || exit 1; }
answer() { local f=$1; shift; while [[ $1 != --jq ]]; do shift; done; jq -r "$2" "$T/$f"; }
runs() { if [[ $2 == *"status=completed&"* ]]; then jq '.workflow_runs[]? |= select((.status // "completed") == "completed")' "$T/$1" > "$T/ended.json"; else cp "$T/$1" "$T/ended.json"; fi; }
case "$*" in
  "workflow run "*) no start ;;
  "run download "*) no download; while [[ $1 != -D ]]; do shift; done; mkdir -p "$2"; cp "$T/report.md" "$2/" 2>/dev/null || : ;;
  *"-F milestone="*) no milestone; no write; echo "https://github.com/o/r/issues/1" ;;
  *"/comments "* | *"/issues "* | *"-X PATCH "*) no write; echo "https://github.com/o/r/issues/1" ;;
  *"/runs?branch=main&"*) no runs; w=${2#*/workflows/}; w=${w%%/*}; f=runs.json; echo x >> "$T/asked"; if [[ -e $T/late.json && $(wc -l < "$T/asked") -ge 3 ]]; then f=late.json; fi; [[ -e $T/$w.json ]] && f=$w.json; runs "$f" "$2"; answer ended.json "$@" ;;
  *"/annotations"*) no notes; echo "${NOTE:-The operation was canceled.}" ;;
  *"/jobs?per_page"*) no jobs; r=${3#*/runs/}; r=${r%%/jobs*}; answer "jobs-${r//\//-}.json" "$@" ;;
  *"/actions/runs/"*) no run; r=${2#*/runs/}; answer "run-${r//\//-}.json" "$@" ;;
  *"/issues?state=open"*) no issues; answer issues.json "$@" ;;
  *) exit 9 ;;
esac
G
chmod +x "$T/gh"
sha=$(printf 'a%.0s' {1..40}); old=$(printf 'b%.0s' {1..40})
run() {
  : > "$T/calls"; : > "$T/asked"
  env T="$T" GH_BIN="$T/gh" NIGHT_POLL_S=0 GH_REPO=o/r GITHUB_SHA="${SHA:-$sha}" GITHUB_EVENT_NAME="${EVENT:-schedule}" GITHUB_RUN_ID=77 GITHUB_WORKFLOW="Load nightly" \
    GITHUB_WORKFLOW_REF="${REF-o/r/.github/workflows/load-nightly.yml@refs/heads/main}" ASSIGNEE=somebody MILESTONE="${MS-9}" bash "$S" "$@" > "$T/out" 2> "$T/err"
}
said() { grep -q -- "$1" "$T/out" "$T/err"; }
called() { grep -q -- "$1" "$T/calls"; }
# night CONCLUSION HOURS [ID [FILE]]: the newest completed run on main, on the commit $old.
night() {
  jq -n --arg c "$1" --argjson h "$2" --argjson id "${3:-88}" --arg s "$old" '{workflow_runs: [{id: $id, event: "schedule", conclusion: $c, head_sha: $s, created_at: (now - $h * 3600 | floor | todateiso8601)}]}' > "$T/${4:-runs.json}"
}
# jobs RUN TITLE NAME=CONCLUSION[=FAILED STEP]...: the jobs of a run, and its title.
jobs() {
  local id=$1 title=$2; shift 2
  jq -n '{jobs: [$ARGS.positional[] | split("=") | {id: 5, name: .[0], conclusion: .[1], steps: ([{name: "Set up job", conclusion: "success"}] + (if .[2] then [{name: .[2], conclusion: "failure"}] else [] end))}]}' --args "$@" > "$T/jobs-$id.json"
  jq -n --arg t "$title" --arg s "${ON:-$old}" '{display_title: $t, head_sha: $s}' > "$T/run-$id.json"
}
# before ID CONCLUSION COMMIT TITLE: one more completed run on main, newer than those there are.
before() {
  jq --argjson id "$1" --arg c "$2" --arg s "$3" --arg t "$4" '.workflow_runs |= [{id: $id, event: "workflow_dispatch", conclusion: $c, head_sha: $s, display_title: $t, created_at: (now - 3600 | floor | todateiso8601)}] + .' "$T/runs.json" > "$T/more.json" && mv "$T/more.json" "$T/runs.json"
}
issues() { jq -n '[$ARGS.positional[] | {number: tonumber, title: "The night is red: Load nightly", pull_request: null}]' --args "$@" > "$T/issues.json"; }

# --- plan
night success 1; jobs 88 "Load nightly"
run plan soak spike; r=$?; [[ $r = 0 && $(cat "$T/out") = $'run=true\nparts=["soak","spike"]\nfrom=' ]]; check "a new commit: every part" $?
SHA=$old run plan soak; [[ $(cat "$T/out") = $'run=false\nparts=[]\nfrom=' ]]; check "a commit with a green night: nothing" $?
SHA=$old EVENT=workflow_dispatch run plan soak; [[ $(head -n 1 "$T/out") = run=true && ! -s $T/calls ]]; check "by hand it always runs" $?
SHA=$old FAIL=runs run plan soak; r=$?; [[ $r = 0 && $(head -n 1 "$T/out") = run=true ]]; check "no answer: it runs" $?
SHA=$old FAIL=run run plan soak; r=$?; [[ $r = 0 && $(head -n 1 "$T/out") = run=true ]]; check "a run that cannot be read: it runs" $?
before 89 failure "$old" "Load nightly"; SHA=$old run plan soak; [[ $(head -n 1 "$T/out") = run=true ]]; check "green, then red by hand on the same commit: it runs" $?
before 90 success "$old" "Load nightly, repeats run 89"; ON=$old jobs 89 "Load nightly"; ON=$old jobs 90 "Load nightly, repeats run 89"
SHA=$old run plan soak; [[ $(head -n 1 "$T/out") = run=false ]]; check "a green repeat of a run on the same commit: nothing" $?
before 91 failure "$sha" "Load nightly"; before 92 success "$old" "Load nightly, repeats run 91"; ON=$sha jobs 91 "Load nightly"; ON=$old jobs 92 "Load nightly, repeats run 91"
SHA=$old run plan soak; [[ $(head -n 1 "$T/out") = run=true ]]; check "a green repeat of a run on another commit: the other parts never ran on this one, it runs" $?
echo '{"workflow_runs":[]}' > "$T/runs.json"; run plan soak; r=$?; [[ $r = 0 && $(head -n 1 "$T/out") = run=true ]]; check "the first night ever: it runs" $?
export EVENT=workflow_dispatch
night failure 3; jobs 88 "Load nightly" "Load and faults: soak=success" "Load and faults: spike=failure=go" "Compared=skipped"
REPEAT=88 run plan soak spike gone; r=$?; [[ $r = 0 && $(cat "$T/out") = $'run=true\nparts=["spike","gone"]\nfrom='"$old" ]]; check "a repeat: the part that failed and the one that never came, with the commit" $?
jobs 87 "Load nightly" "Load and faults: soak=success"; jobs 88 "Load nightly, repeats run 87" "Load and faults: spike=failure=go"
REPEAT=88 run plan soak spike; [[ $(sed -n 2p "$T/out") = 'parts=["spike"]' ]]; check "a repeat of a repeat: what passed in the first night counts" $?
jobs 88 "Load nightly, repeats run 88" "Load and faults: spike=failure=go"
REPEAT=88 run plan soak spike; [[ $? = 1 ]] && said 'could not be read'; check "titles that go in a circle end" $?
jobs 88 "Load nightly" "Load and faults: soak=success" "Load and faults: spike=success" "Compared=failure=merge"
REPEAT=88 run plan soak spike; [[ $(sed -n 2p "$T/out") = 'parts=["soak","spike"]' ]]; check "each part passed, the judgement did not: every part" $?
REPEAT=86 run plan soak; r=$?; [[ $r = 1 && ! -s $T/out ]] && said 'is not the newest'; check "an older run is not repeated" $?
night success 3; REPEAT=88 run plan soak; r=$?; [[ $r = 1 ]] && said 'is green'; check "a green run is not repeated" $?
night failure 48; REPEAT=88 run plan soak; r=$?; [[ $r = 1 ]] && said '48 hours old'; check "an old one neither" $?
night failure 3; FAIL=jobs REPEAT=88 run plan soak; r=$?; [[ $r = 1 && ! -s $T/out ]]; check "jobs that cannot be read: refused" $?
FAIL=run REPEAT=88 run plan soak; [[ $? = 1 ]]; check "a title that cannot be read: refused" $?
FAIL=runs REPEAT=88 run plan soak; [[ $? = 1 ]]; check "runs that cannot be read: refused" $?
jobs 88 "Load nightly" "Load and faults: soak=success" "Load and faults: spike=failure=go"
SHA=$old REPEAT=88 run plan soak spike; r=$?; [[ $r = 1 && ! -s $T/out ]] && said 'found that on this very commit' && said 'spike: failure (go)'; check "a finding is not repeated on its own commit" $?
jobs 88 "Load nightly" "Load and faults: soak=success" "Load and faults: spike=cancelled" "Report the night=failure=Close the issue of a green night, repeat what was cut, report what is red"
SHA=$old REPEAT=88 run plan soak spike; r=$?; [[ $r = 0 && $(sed -n 2p "$T/out") = 'parts=["spike"]' ]]; check "what was cut is, and the red report beside it is no finding" $?
SHA=$old FAIL=jobs REPEAT=88 run plan soak; [[ $? = 1 ]]; check "…but not when nobody can say what it was" $?
ON=$old jobs 87 "Load nightly" "Load and faults: spike=failure=go"; jobs 88 "Load nightly, repeats run 87" "Load and faults: spike=cancelled"
SHA=$old REPEAT=88 run plan soak spike; r=$?; [[ $r = 1 ]] && said 'run 87 found that'; check "a finding of the run before the cut one counts too" $?
jobs 88 "Load nightly" "Load and faults: spike=cancelled"
before 90 failure "$sha" "Load nightly, repeats run 86"; jobs 90 "Load nightly, repeats run 86" "What this night runs=failure=The parts of this night"
REPEAT=88 run plan spike; r=$?; [[ $r = 0 ]] && said 'run 90 is a repeat that was refused: passed over'; check "a refused repeat does not stand before the red night" $?
FAIL=jobs REPEAT=88 run plan spike; [[ $? = 1 ]]; check "…and is not passed over unread" $?
night failure 3; cp "$T/runs.json" "$T/late.json"; night success 20 70
REPEAT=88 run plan spike; r=$?; [[ $r = 0 && $(wc -l < "$T/asked") -eq 3 ]]; check "a run that is listed late is asked for again" $?
rm "$T/late.json"; REPEAT=88 run plan spike; r=$?; [[ $r = 1 && $(wc -l < "$T/asked") -eq 6 ]] && said 'is not the newest'; check "…six times, then refused" $?
night failure 3
REPEAT='88;x' run plan soak; [[ $? = 2 && ! -s $T/calls ]]; check "a run id that is no number is a wrong call" $?
run plan; [[ $? = 2 ]]; check "no part is a wrong call" $?
run plan 'a b'; [[ $? = 2 ]]; check "a part with a blank is a wrong call" $?
REF=o/r/.github/workflows/ci.yml@x run plan soak; [[ $? = 2 ]]; check "outside a night workflow it is a wrong call" $?

# --- collect
jobs 87 "Load nightly" "Load and faults: soak=success" "Load and faults: spike=failure=go"; jobs 88 "Load nightly, repeats run 87" "Load and faults: spike=failure=go"
jobs 77 "Load nightly" "Load and faults: soak=success" "Load and faults: spike=failure=go"
PARTS='["soak","spike"]' run collect "$T/all" soak spike; r=$?; [[ $r = 0 && $(grep -c 'run download 77 ' "$T/calls") = 2 && -d $T/all/night-soak && -d $T/all/night-spike ]]; check "a whole night: every part of this run, each in its folder" $?
REPEAT=88 PARTS='["spike"]' run collect "$T/kept" soak spike; r=$?; [[ $r = 0 && $(grep -c 'run download' "$T/calls") = 2 ]] && called "run download 87 -R o/r -n night-soak -D $T/kept/night-soak" && called "run download 77 -R o/r -n night-spike -D $T/kept/night-spike"; check "a repeat of one part: that one from here, the other from the run it passed in" $?
REPEAT=88 PARTS='["spike"]' run collect "$T/kept" soak spike other; r=$?; [[ $r = 1 ]] && said 'the part other did not run here'; check "a part nobody ran: refused" $?
FAIL=download REPEAT=88 PARTS='["spike"]' run collect "$T/kept" soak; [[ $? = 1 ]]; check "an artifact of an earlier run that is gone: refused" $?
FAIL=download REPEAT=88 PARTS='["spike"]' run collect "$T/kept" spike; r=$?; [[ $r = 0 ]] && said 'spike did not pass and left nothing'; check "a part of this run that did not pass and left nothing: a warning" $?
FAIL=download PARTS='["soak"]' run collect "$T/kept" soak; r=$?; [[ $r = 1 && $(grep -c 'run download' "$T/calls") = 3 ]] && said 'passed here and GitHub does not give'; check "…of one that passed: asked three times, then refused" $?
FAIL=jobs PARTS='["soak"]' run collect "$T/kept" soak; [[ $? = 1 ]]; check "…or when nobody can say whether it passed" $?
run collect "$T/kept" soak; [[ $? = 2 ]]; check "collect without PARTS is a wrong call" $?

# --- since
night success 30 80; jobs 80 "Load nightly" "Load and faults: soak=success" "Load and faults: spike=success"
before 81 failure "$sha" x; jobs 81 x "Load and faults: soak=success" "Load and faults: spike=failure=go"
run since soak; [[ $(cat "$T/out") = "$sha" ]]; check "since: the last run in which the part passed, though the night was red" $?
run since spike; [[ $(cat "$T/out") = "$old" ]]; check "…and an older one for the part that did not" $?
before 82 success "$sha" "x, repeats run 81"; jobs 82 x "Load and faults: spike=success" "Load and faults: soak=skipped"; before 83 failure "$sha" x; jobs 83 x "What this night runs=failure"
run since other; r=$?; [[ $r = 0 && ! -s $T/out ]]; check "a part that never passed: nothing" $?
other=$(printf 'c%.0s' {1..40}); before 84 success "$other" "x, repeats run 81"; jobs 84 x "Load and faults: spike=success"
run since soak; [[ $(cat "$T/out") = "$sha" ]]; check "a green repeat without the part says nothing about it" $?
before 85 success "$other" x; jobs 85 x "What this night runs=success"; run since soak; [[ $(cat "$T/out") = "$other" ]]; check "a green night that ran nothing counts" $?
FAIL=jobs run since soak; [[ $? = 1 && ! -s $T/out ]]; check "jobs that cannot be read: refused" $?
FAIL=runs run since soak; [[ $? = 1 && ! -s $T/out ]]; check "runs that cannot be read: refused" $?
run since; [[ $? = 2 ]]; check "since without a part is a wrong call" $?

# --- report
export RUN=true RESULTS="question=success load=failure compared=failure"
issues
jobs 77 "Load nightly" "Load and faults: soak=cancelled" "Load and faults: spike=failure" "Compared=failure=Every needed job passed" "Ready=success"
run report; r=$?; [[ $r = 0 ]] && called 'workflow run load-nightly.yml -R o/r --ref main -f repeat=77' && ! called '/issues'; check "cut, or the machine lost: repeated once by itself, no issue" $?
jobs 77 "Load nightly" "Load and faults: soak=failure=Run actions/checkout@v7" "Load and faults: spike=failure=Pull the images of the stack"
run report; called 'workflow run load-nightly.yml'; check "an action or a pull that failed is the machine's" $?
jobs 77 "Load nightly" "Load and faults: soak=cancelled" "DAST: zap=failure=Upload SARIF to code scanning"
run report; r=$?; [[ $r = 0 ]] && called 'workflow run load-nightly.yml'; check "an upload to code scanning too, and the run is not red for it" $?
NOTE='The run was canceled by @somebody.' run report; r=$?; [[ $r = 1 ]] && ! called '^workflow run load' && called 'cancelled by hand'; check "cancelled by hand is not cut: an issue, no repeat" $?
NOTE='The job has exceeded the maximum execution time of 15m0s' run report; called '^workflow run load'; check "out of time is" $?
FAIL=notes run report; called '^workflow run load'; check "…and so is what GitHub does not explain" $?
REPEAT=76 run report; r=$?; [[ $r = 1 ]] && ! called '^workflow run load' && called 'title=The night is red: Load nightly'; check "cut again in the repeat: an issue, no third run" $?
FAIL=start run report; r=$?; [[ $r = 1 ]] && called 'title=The night is red'; check "a repeat that cannot be started: an issue" $?
jobs 77 "Load nightly" "Load and faults: soak=cancelled" "Load and faults: spike=failure=The scenarios of the part"
run report; r=$?; [[ $r = 1 ]] && ! called 'workflow run load-nightly.yml -R' && called 'repos/o/r/issues -f title=The night is red: Load nightly -f body='; check "one finding beside a cut: an issue at once" $?
called 'finding Load and faults: spike: failure (The scenarios of the part)' && called 'broken Load and faults: soak: cancelled' && called 'actions/runs/77'; check "…it names each job, and why" $?
called 'gh workflow run load-nightly.yml --ref main -f repeat=77'; check "…and the command that repeats the red parts" $?
called 'assignees\[\]=somebody' && called '-F milestone=9 '; [[ $? = 0 && $(grep -c 'title=' "$T/calls") = 1 ]]; check "…once, with its assignee and its milestone" $?
FAIL=milestone run report; r=$?; [[ $r = 1 && $(grep -c 'title=' "$T/calls") = 2 ]]; check "a milestone GitHub refuses: opened without it" $?
MS='' run report; r=$?; [[ $r = 1 ]] && ! called 'milestone='; check "no milestone named: without one" $?
issues 41 52; run report; r=$?; [[ $r = 1 ]] && called 'repos/o/r/issues/41/comments -f body=' && ! called 'title='; check "an open issue is commented, no second one opened" $?
called 'creator=github-actions%5Bbot%5D'; check "…asked for the workflow's own issues alone" $?
printf 'SURVIVED a.ts:1\n' > "$T/report.md"
REPORT_ARTIFACT=load REPORT_FILE=report.md run report; called 'SURVIVED a.ts:1'; check "the report's head is in it" $?
awk 'BEGIN { s = "x"; for (i = 0; i < 13; i++) s = s s; for (i = 0; i < 60; i++) print s }' > "$T/report.md"
REPORT_ARTIFACT=load REPORT_FILE=report.md run report; r=$?; n=$(tr -cd x < "$T/calls" | wc -c); [[ $r = 1 && $((n / 100)) -ge 199 && $((n / 100)) -le 201 ]]; check "a report of long lines is cut, and does not hold the issue back" $?
FAIL=download REPORT_ARTIFACT=load REPORT_FILE=report.md run report; r=$?; [[ $r = 1 ]] && called 'issues/41/comments'; check "no report does not hold it back" $?
issues; FAIL=jobs run report; r=$?; [[ $r = 1 ]] && called 'title=' && called 'could not be read'; check "jobs that cannot be read: an issue, no repeat" $?
FAIL=issues run report; r=$?; [[ $r = 1 ]] && ! called 'title='; check "open issues that cannot be read: red, no second issue" $?
FAIL=write run report; [[ $? = 1 ]]; check "an issue GitHub refuses is red" $?
export RESULTS="question=success load=success compared=success"
run report; r=$?; [[ $r = 0 ]] && ! called '-f '; check "green and no issue: nothing is written" $?
issues 41; run report; r=$?; [[ $r = 0 ]] && called 'issues/41/comments -f body=Green again' && called '-X PATCH repos/o/r/issues/41 -f state=closed'; check "green: the open issue is closed" $?
FAIL=write run report; [[ $? = 1 ]]; check "an issue that cannot be closed is red" $?
issues; RUN=false RESULTS="question=success load=skipped" run report; r=$?; [[ $r = 0 ]] && ! called '-f '; check "nothing new to run: green" $?
REPEAT=76 RESULTS="question=success load=success zap=skipped" run report; r=$?; [[ $r = 0 ]] && ! called '-f '; check "a part a repeat leaves out: green" $?
RESULTS="question=success load=skipped" run report; called 'title=\|workflow run'; check "a part skipped in a night that ran is red" $?
RESULTS='' run report; [[ $? = 2 ]]; check "report without RESULTS is a wrong call" $?
issues; night failure 3; jobs 77 "Load nightly, repeats run 88" "What this night runs=failure=The parts of this night"
export REPEAT=88 RESULTS="question=failure load=skipped"
run report; r=$?; [[ $r = 1 ]] && called 'was refused and judged nothing' && called 'repeat=88'; check "a refused repeat: the issue names the night that is still red" $?
night success 3; run report; r=$?; [[ $r = 1 ]] && ! called 'title='; check "…and none is opened over a green one" $?
FAIL=runs run report; r=$?; [[ $r = 1 ]] && called 'title='; check "…or when nobody can say" $?
unset RESULTS RUN REPEAT

# --- clear
mkdir "$T/w"; touch "$T/w/a-nightly.yml" "$T/w/b-nightly.yml" "$T/w/ci.yml"
export NIGHT_WORKFLOWS=$T/w REF=
export GITHUB_STEP_SUMMARY=$T/summary
B=b-nightly.yml.json
noticed() { said "^::notice::.*$1" && grep -q -- "$1" "$T/summary"; }
clears() { : > "$T/summary"; run clear; }
night success 47; clears; r=$?; [[ $r = 0 && ! -s $T/summary ]] && said 'no night has an open fault' && said 'b-nightly.yml: green 47 hours' && ! called '-f ' && ! called 'ci.yml'; check "each night green: a release goes on, and nothing is written" $?
night failure 1 5 $B; jobs 5 x "Load and faults: soak=success" "Load and faults: spike=failure=go"
clears; r=$?; [[ $r = 1 ]] && said '^::error::Run 5 of b-nightly.yml found a fault.*-f repeat=5' && said 'finding Load and faults: spike: failure (go)' && said 'a-nightly.yml: green' && grep -q 'found a fault' "$T/summary"; check "a finding in one night of two: refused, with what it is and the way to repeat it" $?
night failure 60 5 $B; clears; r=$?; [[ $r = 1 ]] && said 'found a fault' && said 'too old to be repeated' && ! said 'repeat=5'; check "an old finding nobody repaired: refused, with a whole night as the way" $?
night success 48 5 $B; clears; r=$?; [[ $r = 0 ]] && noticed '48 hours old'; check "a green night that is too old: a notice" $?
NIGHT_MAX_AGE_HOURS=50 clears; r=$?; [[ $r = 0 && ! -s $T/summary ]]; check "…within a longer NIGHT_MAX_AGE_HOURS none" $?
NIGHT_MAX_AGE_HOURS=soon run clear; [[ $? = 2 && ! -s $T/calls ]]; check "a limit that is no number is a wrong call" $?
echo '{"workflow_runs":[]}' > "$T/$B"; clears; r=$?; [[ $r = 0 ]] && noticed 'No night of b-nightly.yml has said anything'; check "a night that never ran, or whose first run is still going: a notice" $?
jq -n --arg s "$old" '{workflow_runs: [{id: 5, event: "schedule", status: "in_progress", conclusion: null, run_attempt: 1, head_sha: $s, created_at: (now | floor | todateiso8601)}]}' > "$T/$B"
clears; r=$?; [[ $r = 0 ]] && said 'run 5 is still going' && noticed 'has said anything'; check "…and so is a first run that has not ended" $?
jq -n '{workflow_runs: [{id: 99, event: "pull_request", conclusion: "failure", created_at: (now | floor | todateiso8601)}]}' > "$T/$B"
clears; r=$?; [[ $r = 0 ]] && noticed 'has said anything'; check "a pull request's run is no night" $?
night cancelled 1 5 $B; jobs 5 x "Load and faults: soak=cancelled" "Load and faults: spike=success"
clears; r=$?; [[ $r = 0 ]] && said "run 5 ended 'cancelled' and found nothing" && noticed 'has said anything'; check "a night that was cancelled: a notice" $?
night failure 1 5 $B; jobs 5 x "Load and faults: soak=timed_out" "Load and faults: spike=failure=Pull the images of the stack"
clears; r=$?; [[ $r = 0 ]] && noticed 'has said anything'; check "a night that was cut and lost a machine: a notice" $?
jobs 5 x "Judged: weight=failure=The check could be made" "Mutation check: mutants=failure=Prepare the next cost file"
clears; r=$?; [[ $r = 0 ]] && said 'found nothing' && noticed 'has said anything'; check "a check that could not be made and a helper that failed: a notice" $?
FAIL=jobs clears; r=$?; [[ $r = 0 ]] && noticed 'jobs of run 5 .* could not be read'; check "a red night whose jobs cannot be read: a notice" $?
# later ID CONCLUSION TITLE: one more run of the second workflow, newer than those there are
later() { cp "$T/$B" "$T/runs.json"; before "$1" "$2" "$sha" "$3"; cp "$T/runs.json" "$T/$B"; night success 1; }
night failure 9 5 $B; jobs 5 x "Load and faults: spike=failure=go"; later 6 cancelled x; jobs 6 x "Load and faults: spike=cancelled"
clears; r=$?; [[ $r = 1 ]] && said "run 6 ended 'cancelled'" && said 'Run 5 of b-nightly.yml found a fault.*repeat=6'; check "a finding, and a later run that was cut: the fault is still open, refused" $?
# the command clear prints, given to plan
accepted() { local n; n=$(sed -n 's/^::error::.*-f repeat=\([0-9]*\).*/\1/p' "$T/out"); [[ -n $n ]] || return 1; cp "$T/$B" "$T/load-nightly.yml.json"; EVENT=workflow_dispatch REF=o/r/.github/workflows/load-nightly.yml@x REPEAT=$n run plan soak spike; local r=$?; rm "$T/load-nightly.yml.json"; return $r; }
accepted; r=$?; [[ $r = 0 && $(head -n 1 "$T/out") = run=true ]]; check "…with a command that plan accepts" $?
night failure 60 5 $B; later 6 cancelled x; clears; r=$?; [[ $r = 1 ]] && said 'Run 5 .*repeat=6'; check "…an old finding with a young run after it: that one is repeated" $?
accepted; check "…which plan accepts too" $?
night failure 9 5 $B; later 6 cancelled x
# rerun ID ATTEMPT: that run is run again and has not ended
rerun() { jq --argjson id "$1" --argjson n "$2" '.workflow_runs |= map(if .id == $id then . + {status: "in_progress", conclusion: null, run_attempt: $n} else . end)' "$T/$B" > "$T/more.json" && mv "$T/more.json" "$T/$B"; }
cp "$T/$B" "$T/kept.json"; night failure 1 5 $B; rerun 5 2; jobs 5 x "Load and faults: spike=success"
echo '{"conclusion":"failure"}' > "$T/run-5-attempts-1.json"; cp "$T/jobs-5.json" "$T/jobs-now.json"; jobs 5 x "Load and faults: spike=failure=go"; mv "$T/jobs-5.json" "$T/jobs-5-attempts-1.json"; mv "$T/jobs-now.json" "$T/jobs-5.json"
clears; r=$?; [[ $r = 1 ]] && said 'Run 5 .*found a fault.*wait for run 5'; check "a finding whose run is being run again: judged by the attempt before, refused" $?
FAIL=run clears; r=$?; [[ $r = 0 ]] && noticed 'attempt before could not be read'; check "…which cannot be read: a notice" $?
echo '{"conclusion":"success"}' > "$T/run-5-attempts-1.json"; clears; r=$?; [[ $r = 0 && ! -s $T/summary ]]; check "…which was green: a release goes on" $?
mv "$T/kept.json" "$T/$B"; jobs 5 x "Load and faults: spike=failure=go"
later 7 success "x, repeats run 5"; clears; r=$?; [[ $r = 0 && ! -s $T/summary ]]; check "…until the repeat of its red parts is green" $?
later 8 failure "x, repeats run 5"; jobs 8 x "What this night runs=failure=The parts of this night"; clears; r=$?; [[ $r = 0 ]]; check "a refused repeat after it does not stop a release" $?
later 9 failure x; jobs 9 x "What this night runs=success" "Load and faults: soak=failure=go"; clears; [[ $? = 1 ]]; check "a new finding does" $?
echo '{"message":"Not Found"}' > "$T/$B"; clears; r=$?; [[ $r = 0 ]] && noticed 'runs of b-nightly.yml on main could not be read'; check "an answer without runs: a notice" $?
echo '{"workflow_runs":[{"id": 88, "event": "schedule", "conclusion":"success"}]}' > "$T/$B"; clears; r=$?; [[ $r = 0 ]] && noticed 'could not be read'; check "a run without its time: a notice" $?
FAIL=runs clears; r=$?; [[ $r = 0 ]] && noticed 'runs of a-nightly.yml on main could not be read'; check "runs that cannot be read: a notice" $?
night failure 1 5 a-nightly.yml.json; jobs 5 x "Load and faults: spike=failure=go"; clears; r=$?; [[ $r = 1 ]] && noticed 'runs of b-nightly.yml'; check "…and they hide no finding of the other night" $?
rm "$T/a-nightly.yml.json"
for f in "$here"/../.github/workflows/*-nightly.yml; do
  : > "$T/out"; grep -qx '    name: What this night runs' "$f" && grep -qx '        name: The parts of this night' "$f" && grep -qx '      - name: Close the issue of a green night, repeat what was cut, report what is red' "$f"; check "${f##*/} has the names this script goes by" $?
done
rm "$T"/w/*-nightly.yml; clears; r=$?; [[ $r = 0 ]] && noticed 'holds no night workflow'; check "no night workflow: a notice" $?
run other; [[ $? = 2 && ! -s $T/calls ]]; check "another word is a wrong call" $?

# --- try
for n in 0 1 2 3; do
  : > "$T/output"; GITHUB_OUTPUT=$T/output bash "$S" try bash -c "exit $n" > "$T/out" 2> "$T/err"; r=$?
  if [[ $n = 2 ]]; then [[ $r = 0 && $(cat "$T/output") = unchecked=true ]] && said '::warning::the check could not be made'; else [[ $r = "$n" && ! -s $T/output ]]; fi
  check "a check that ends with $n" $?
done
bash "$S" try > "$T/out" 2> "$T/err"; [[ $? = 2 ]]; check "try without a command is a wrong call" $?

echo "night.test.sh: $pass passed, $fail failed"
[[ $fail -eq 0 && $pass -ge 114 ]]
