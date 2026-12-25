#!/usr/bin/env bash
# mutation-night.test.sh: the self-test of scripts/mutation-night.sh, against a stand-in gh that writes its calls down.
# No network. The last line is the tally; exit 1 when a check failed.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
S=${NIGHT_SCRIPT:-$here/mutation-night.sh}
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pass=0; fail=0
check() { if [[ $2 -eq 0 ]]; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "  ✗ $1"; fi; }
cat > "$T/gh" <<'G'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$T/calls"
case "$*" in
  *"/runs?head_sha="*) [[ -z ${GREEN_FAILS:-} ]] || exit 1; echo "${GREEN-0}" ;;
  *"/jobs?per_page"*) [[ -z ${JOBS_FAIL:-} ]] || exit 1; echo "- Mutation / Mutation shard (7): failure" ;;
  *"/issues?state=open"*) [[ -z ${LIST_FAILS:-} ]] || exit 1; printf '%s' "${OPEN:-}" ;;
  *"-F milestone="*) [[ -z ${NO_MILESTONE:-}${WRITE_FAILS:-} ]] || exit 1; echo "https://github.com/o/r/issues/1" ;;
  *"/comments "* | *"/issues "*) [[ -z ${WRITE_FAILS:-} ]] || exit 1; echo "https://github.com/o/r/issues/1" ;;
  *) exit 9 ;;
esac
G
chmod +x "$T/gh"
sha=$(printf 'a%.0s' {1..40})
run() { : > "$T/calls"; env T="$T" GH_BIN="$T/gh" GH_REPO=o/r GITHUB_SHA="$sha" GITHUB_EVENT_NAME="${EVENT:-schedule}" GITHUB_RUN_ID=77 ASSIGNEE=somebody MILESTONE="${MS-9}" bash "$S" "$@" > "$T/out" 2> "$T/err"; }

run needed; r=$?; [[ $r = 0 && $(cat "$T/out") = run=true ]]; check "a new commit is run" $?
grep -q "mutation-nightly.yml/runs?head_sha=$sha&status=success" "$T/calls"; check "…asked for green runs of this very commit" $?
GREEN=1 run needed; [[ $(cat "$T/out") = run=false ]]; check "a commit with a green run is not run again" $?
EVENT=workflow_dispatch GREEN=1 run needed; [[ $(cat "$T/out") = run=true && ! -s $T/calls ]]; check "by hand it always runs" $?
GREEN_FAILS=1 run needed; r=$?; [[ $r = 0 && $(cat "$T/out") = run=true ]]; check "no answer: it runs" $?
GREEN=null run needed; [[ $(cat "$T/out") = run=true ]]; check "an answer that is no number: it runs" $?

run report; r=$?; [[ $r = 0 ]] && grep -q 'repos/o/r/issues -f title=The nightly mutation run is red -f body=' "$T/calls"; check "no open issue: one is opened" $?
grep -qF 'assignees[]=somebody' "$T/calls" && grep -q -- '-F milestone=9 ' "$T/calls"; [[ $(grep -c "title=" "$T/calls") = 1 ]]; check "…once, with its assignee and its milestone" $?
grep -q 'actions/runs/77' "$T/calls" && grep -q 'Mutation shard (7): failure' "$T/calls"; check "…and names the run and the job" $?
grep -q 'creator=github-actions%5Bbot%5D' "$T/calls"; check "…asked for the workflow's own issues alone" $?
NO_MILESTONE=1 run report; r=$?; [[ $r = 0 ]] && tail -n 1 "$T/out" | grep -q issues/1; check "a milestone GitHub refuses: opened without it" $?
MS= run report; r=$?; [[ $r = 0 ]] && ! grep -q -- "milestone=" "$T/calls"; check "no milestone named: without one" $?
OPEN=$'41\n52\n' run report; r=$?; [[ $r = 0 ]] && grep -q 'repos/o/r/issues/41/comments -f body=' "$T/calls" && ! grep -q 'title=' "$T/calls"; check "an open issue is commented, no second one opened" $?
printf 'SURVIVED a.ts:1\n' > "$T/report.md"
REPORT="$T/report.md" run report; grep -q 'SURVIVED a.ts:1' "$T/calls"; check "the report's head is in it" $?
JOBS_FAIL=1 run report; r=$?; [[ $r = 0 ]] && grep -q 'title=' "$T/calls"; check "jobs that cannot be read do not hold it back" $?
LIST_FAILS=1 run report; r=$?; [[ $r = 1 ]] && ! grep -q 'title=' "$T/calls"; check "open issues that cannot be read: red, no second issue" $?
WRITE_FAILS=1 run report; [[ $? = 1 ]]; check "an issue GitHub refuses is red" $?
OPEN=41 WRITE_FAILS=1 run report; [[ $? = 1 ]]; check "a comment GitHub refuses is red" $?
run clear; r=$?; [[ $r = 0 ]] && grep -q 'issues?state=open&creator=github-actions%5Bbot%5D' "$T/calls" && ! grep -q -- ' -f ' "$T/calls"; check "no open issue: a release goes on, and nothing is written" $?
OPEN=$'41\n' run clear; r=$?; [[ $r = 1 ]] && grep -q 'issue #41 is open' "$T/out"; check "an open one: refused, with its number" $?
LIST_FAILS=1 run clear; r=$?; [[ $r = 1 ]] && grep -q 'could not be read' "$T/out"; check "open issues that cannot be read: refused, and it says so" $?
OPEN='{"message":"x"}' run clear; r=$?; [[ $r = 1 ]] && grep -q 'could not be read' "$T/out"; check "an answer that is no number: refused" $?
run other; [[ $? = 2 && ! -s $T/calls ]]; check "another word is a wrong call" $?

echo "mutation-night.test.sh: $pass passed, $fail failed"
[[ $fail -eq 0 ]]
