#!/usr/bin/env bash
# full-run-green.test.sh
#
# The self-test of scripts/full-run-green.sh (TST-002): a release goes on only
# after a green full mutation run since the last X.Y.0, the newest one counts,
# and a red, unfinished, cancelled, missing or unreadable one is a refusal. It
# runs in a repository of its own with a stub for gh.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
pass=0 fail=0

mkdir -p "$tmp/bin" "$tmp/repo/.github/workflows"
cat >"$tmp/bin/gh" <<'STUB'
#!/usr/bin/env bash
[[ -z ${STUB_FAIL:-} ]] || exit 1
jqf=""
prev=""
for a in "$@"; do
  if [[ $prev == --jq ]]; then jqf=$a; fi
  prev=$a
done
jq -r "$jqf" <<<"{\"workflow_runs\":[$STUB_RUNS]}"
STUB
chmod +x "$tmp/bin/gh"

cd "$tmp/repo" || exit 2
g() { git -c user.name=t -c user.email=t@example.org -c commit.gpgsign=false -c tag.gpgsign=false -c core.hooksPath=/dev/null "$@"; }
commit() {
  g add -A
  g commit -q --allow-empty -m "$1"
  g rev-parse HEAD
}
g init -q
wf=.github/workflows/release.yml
printf 'jobs:\n  mutation:\n    uses: ./.github/workflows/mutation.yml\n' >"$wf"
v10=$(commit 1.0.0)
g tag -a v1.0.0 -m v1.0.0
printf 'jobs:\n  full-mutation:\n    # starts ./.github/workflows/mutation.yml\n' >"$wf"
patch=$(commit 1.0.1)
g tag -a v1.0.1 -m v1.0.1

run() { printf '{"created_at":"2026-12-%sT00:00:00Z","head_sha":"%s","status":"%s","conclusion":%s,"html_url":"u"}' "$1" "$2" "$3" "$4"; }
# expect CODE WHAT TEXT RUNS
expect() {
  local code=$1 what=$2 text=$3 got=0
  STUB_RUNS=$4 PATH=$tmp/bin:$PATH GH_REPO=o/r bash "$here/full-run-green.sh" >"$tmp/out" 2>&1 || got=$?
  if [[ $got -eq $code ]] && grep -qF -- "$text" "$tmp/out"; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    echo "FAIL: $what: exit $got, not $code with '$text'" >&2
    cat "$tmp/out" >&2
  fi
}

expect 0 "X.Y.0 judged every mutant itself" "v1.0.0 judged every mutant before it was published" ""
expect 1 "a red run counts there too" "completed, failure" "$(run 01 "$patch" completed '"failure"')"

v11=$(commit 1.1.0)
g tag -a v1.1.0 -m v1.1.0
fix=$(commit "a fix on main")
g tag -a v1.2.0-rc.0 -m rc
expect 1 "no run" "v1.1.0 has no full mutation run" ""
expect 1 "a run from before X.Y.0" "v1.1.0 has no full mutation run" "$(run 01 "$v10" completed '"success"')"
expect 0 "the run on the tag" "since v1.1.0 passed" "$(run 02 "$v11" completed '"success"')"
expect 1 "a red run" "completed, failure" "$(run 02 "$v11" completed '"failure"')"
expect 1 "a cancelled run" "completed, cancelled" "$(run 02 "$v11" completed '"cancelled"')"
expect 1 "an unfinished run" "in_progress, none" "$(run 02 "$v11" in_progress null)"
expect 0 "red, then repaired on main" "passed" "$(run 03 "$fix" completed '"success"'),$(run 02 "$v11" completed '"failure"')"
expect 1 "green, then red on main" "completed, failure" "$(run 02 "$v11" completed '"success"'),$(run 03 "$fix" completed '"failure"')"
expect 1 "a green run of another branch" "has no full mutation run" "$(run 03 "$(printf '9%.0s' {1..40})" completed '"success"')"
export STUB_FAIL=1
expect 1 "runs that cannot be read" "could not be read" ""
unset STUB_FAIL
g tag -d v1.0.0 v1.1.0 v1.0.1 v1.2.0-rc.0 >/dev/null
expect 1 "a checkout without tags" "no tag vX.Y.0" ""

echo "full-run-green.test.sh: $pass passed, $fail failed"
[[ $fail -eq 0 ]]
