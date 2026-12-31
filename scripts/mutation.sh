#!/usr/bin/env bash
# mutation.sh pr BASE [REPORT] | full [REPORT] | select full DIR | select BASE DIR REPORTS | shard K/N OUTDIR | gather OUTDIR [REPORT [SINCE]]
#
# Mutation testing of the domain, access and admission code (TST-002,
# issue #17) with Gremlins, scored by internal/testkit/mutgate against the
# scope of test/mutation/scope.tsv and the equivalents of
# test/mutation/equivalent.tsv.
#
#   pr BASE  the changed code of HEAD against BASE (a ref; the merge base is
#            used): the added or changed code lines of in-scope files, plus,
#            for a changed test file, every file of its package. Only the
#            scope roots the change touches are mutated. Fails below 80 %,
#            on zero mutants for changed in-scope code, and, when tests
#            changed, on a mutant the base kills and HEAD does not: the same
#            roots are mutated at the base too, so deleting an assertion is
#            red whatever the score.
#   full     every in-scope mutant (per minor release). Fails below 70 %,
#            and on a stale equivalent entry. It runs the units of the full
#            run one after another (mutgate -plan -shard 1/1).
#   select full DIR | select BASE DIR REPORTS
#            what a night mutates: every unit (full), or, to repeat a red
#            night of the commit BASE whose units' reports lie under REPORTS,
#            the in-scope packages that changed since, those whose code or
#            tests depend on one that did, and those with a unit that left no
#            report there. The reports of the other packages are kept in
#            DIR/kept, and gather judges both together, as in a whole night.
#            It writes the packages to DIR/only.txt (no file: every one),
#            builds Gremlins once into DIR for the shards, and prints the
#            matrix of the shards as GitHub output lines (count, shards), the
#            least number that keeps each within 420 s (shard_test.go,
#            shardBudget). MUTATION_ONLY names that file to shard.
#            A package counts as changed with any file of it, one under its
#            testdata too; a package that imports it only with a file that is
#            no test. A file outside every package (test/, api/) counts for
#            the packages whose tests read outside their own directory. A
#            changed go.mod, go.sum, scope, cost table or mutation tool is a
#            full run.
#            What cannot be read (the base, a package's dependencies) is an
#            error, never a shorter list (scripts/mutation.test.sh).
#   shard K/N OUTDIR
#            the Gremlins runs of shard K of N of the full run's units, one
#            JSON report per unit (NAME.json) into OUTDIR, and no score:
#            mutation.yml runs the shards of a full run as parallel jobs. A
#            unit is a package under a scope root, or, for a costly package,
#            a group of its files or of one file's mutators; the units are
#            dealt to the shards by their estimated cost (mutgate -plan
#            -shard, internal/testkit/mutgate/units.go, with the seconds per
#            mutant of test/mutation/cost.tsv). Exit 2 on a bad K/N or a
#            shard with no unit, 1 when a unit's run wrote no report.
#   gather OUTDIR [REPORT [SINCE]]
#            the full-mode gate over the reports the shards wrote into OUTDIR
#            (it may hold subdirectories, one per shard): the same score and
#            the same findings as full, and exit 2 when a unit has no report
#            or has two. With SINCE (a commit) the packages under test with a
#            changed file of their own are held to the minimum by themselves
#            too, from the same reports, whatever else changed.
#
# A change that touches no in-scope code mutates nothing and passes, and
# says so. The report (default mutation-report.md) carries the counts and
# every survivor. Gremlins runs as go run of v0.6.0, the way the other CI
# tools run: the version resolves through the tool's own go.mod and is
# verified against the checksum database, and it never enters this
# module's dependencies. GREMLINS names an installed binary instead.
#
# Exit 0 at or above the target, 1 below it or on a gate finding, 2 on a
# usage error or an input that cannot be read.
set -euo pipefail
# bash drops -e inside $(...): a command that fails there would only shorten
# its output. Bash 4.4 and newer keep it with this option; macOS's 3.2 has
# none, so what runs in one also says || return itself.
shopt -s inherit_errexit 2>/dev/null || true

cd "$(dirname "$0")/.."

mode=${1:-}
scope=test/mutation/scope.tsv
equivalent=test/mutation/equivalent.tsv
cost=test/mutation/cost.tsv
work=$(mktemp -d)
cleanup() {
  if [[ -d $work/base ]]; then git worktree remove --force "$work/base" >/dev/null 2>&1 || true; fi
  rm -rf "$work"
}
trap cleanup EXIT

# A timeout counts against the score, so it must mean a hang, not a busy
# runner: Gremlins' default timeout timed out mutants whose tests fail in
# well under a second on a loaded machine; 30 times the clean run did not.
gremlins=(go run github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0)
if [[ -n ${GREMLINS:-} ]]; then gremlins=("$GREMLINS"); fi
# A scope row that names its files mutates only those files. Gremlins mutates
# every file of the package and the gate counts only the listed ones, so the
# rest were run and thrown away: the 0.4.0 release ran 841 mutants of
# internal/adapters/httpapi in 24.6 minutes for the 73 of auth.go, key.go and
# limits.go. Gremlins matches -E against the path in the package.
excludes() {
  local root=$1 files f base
  files=$(awk -F'\t' -v r="$root" '$0 !~ /^#/ && $1 == r { print $2; exit }' "$scope")
  [[ -n $files && $files != '*' ]] || return 0
  for f in "$root"/*.go; do
    base=${f##*/}
    [[ -e $f && $base != *_test.go ]] || continue
    [[ ",$files," == *",$base,"* ]] && continue
    printf '%s\n' -E "^${base//./\\.}\$"
  done
}
# -count=1: the timeout is 30 times Gremlins' coverage run, and a coverage
# run answered from the test cache (a package run twice, as the units of one
# package are, or tests run just before) takes milliseconds and times every
# mutant out.
# MUTATION_RUN: a test that repeats one path thousands of times takes it once
# (TestResolveTheWorldWithEachReadFailing).
unleash() {
  MUTATION_RUN=1 GOFLAGS="${GOFLAGS:+$GOFLAGS }-count=1" "${gremlins[@]}" unleash --silent --invert-logical --invert-loopctrl --timeout-coefficient 30 "$@"
}
mutate() {
  local ex=() a
  while IFS= read -r a; do ex+=("$a"); done < <(excludes "${2#./}")
  unleash ${ex[@]+"${ex[@]}"} --output "$1" "$2"
}
gate() { go run ./internal/testkit/mutgate -scope "$scope" -equivalent "$equivalent" -cost "$cost" ${MUTATION_ONLY:+-only "$MUTATION_ONLY"} "$@"; }
usage="usage: mutation.sh pr BASE [REPORT] | full [REPORT] | select full DIR | select BASE DIR REPORTS | shard K/N OUTDIR | gather OUTDIR [REPORT [SINCE]]"
# changes BASE: the files that changed since BASE, one a line. A file that moved is a change of both its packages
# (--no-renames), an entry of the equivalents a change of the file it names.
changes() {
  git diff --no-renames --name-only "$1" HEAD || return
  git diff --no-renames -U0 "$1" HEAD -- "$equivalent" | sed -nE 's/^[+-]([^:+ -][^:]*\.go):.*/\1/p' || return
}
in_scope() { gate -mode full -min 70 -plan -shard 1/1 | cut -f2 | sort -u; }
# holds DIR CHANGES: a file of the package itself, or of its testdata, is among the changes.
holds() { grep -qE "^$1/([^/]+|testdata/.*)\$" <<<"$2"; }
# own BASE: the in-scope package directories with a changed file of their own. Runs in $(...), as affected does.
own() {
  local dirs changed d
  dirs=$(in_scope) || return
  changed=$(changes "$1") || return
  for d in $dirs; do
    if holds "$d" "$changed"; then echo "$d"; fi
  done
}
# affected BASE: the in-scope package directories whose mutants a change since
# BASE may judge otherwise, "*" for all of them. It runs in $(...), so
# every read that can fail returns.
affected() {
  local base=$1 module dirs changed code outside f d deps
  module=$(go list -m) || return
  dirs=$(in_scope) || return
  changed=$(changes "$base") || return
  if grep -qE '^(go\.(mod|sum)|scripts/mutation\.sh|test/mutation/(scope|cost)\.tsv|internal/testkit/mutgate/.*)$' <<<"$changed"; then
    echo '*'
    return
  fi
  # The package directories whose code changed (no test, no testdata), and
  # whether a file outside every package did.
  code=$work/code outside=0
  : >"$code"
  while IFS= read -r f; do
    [[ -n $f ]] || continue
    case $f in
      *_test.go | */testdata/*) ;;
      cmd/* | internal/*) dirname "$f" >>"$code" ;;
      test/* | api/*) outside=1 ;;
    esac
  done <<<"$changed"
  sort -u -o "$code" "$code" || return
  for d in $dirs; do
    if holds "$d" "$changed"; then
      echo "$d"
      continue
    fi
    if [[ $outside -eq 1 ]] && grep -qsE '"\.\./|"\.\."' "$d"/*_test.go; then
      echo "$d"
      continue
    fi
    deps=$(go list -deps -test -f '{{.ImportPath}}' "./$d") || return
    deps=$(sed -E 's/ .*//; s/(_test|\.test)$//' <<<"$deps" | sed -n "s#^$module/##p" | sort -u | comm -12 - "$code") || return
    if [[ -n $deps ]]; then
      echo "$d"
    fi
  done
}
# mutate_unit OUTDIR LINE: the Gremlins run of a plan line of mutgate (the
# unit's name, its directory and its Gremlins arguments: the -E excludes and
# the mutators switched off, tab-separated) into OUTDIR/NAME.json.
mutate_unit() {
  local u
  IFS=$'\t' read -r -a u <<<"$2"
  echo "mutation: ${u[0]} (${u[1]})"
  unleash "${u[@]:2}" --output "$1/${u[0]}.json" "./${u[1]}"
  if [[ ! -f $1/${u[0]}.json ]]; then
    echo "mutation: the run of the unit ${u[0]} wrote no report" >&2
    return 1
  fi
}

# judge DIR REPORT MIN: the gate over the units of a full run (with MUTATION_ONLY, of those packages), each with its one report
# somewhere in DIR.
judge() {
  local dir=$1 report=$2 min=$3 planned name f args=() found
  planned=$(gate -mode full -min "$min" -plan -shard 1/1) || return 2
  while IFS=$'\t' read -r name _; do
    found=()
    while IFS= read -r f; do found+=("$f"); done < <(find "$dir" -type f -name "$name.json")
    if [[ ${#found[@]} -ne 1 ]]; then
      echo "mutation: gather: ${#found[@]} report(s) for the unit $name in $dir, not one: a shard did not finish, or two ran it" >&2
      return 2
    fi
    args+=("$name=${found[0]}")
  done <<<"$planned"
  gate -mode full -min "$min" -report "$report" "${args[@]}"
}

case "$mode" in
  pr)
    base=${2:-}
    report=${3:-mutation-report.md}
    min=80
    if [[ -z $base ]]; then
      echo "$usage" >&2
      exit 2
    fi
    if ! from=$(git merge-base "$base" HEAD); then
      echo "mutation: no merge base of $base and HEAD; fetch the base with full history" >&2
      exit 2
    fi
    changed=$work/changed.tsv
    # Added or changed code lines; a comment or blank line is not code, and
    # a deletion marks the lines around it.
    git diff -U0 --no-renames --no-color --no-ext-diff "$from" HEAD -- '*.go' ':!*_test.go' | awk '
      /^\+\+\+ / { f = ($2 == "/dev/null") ? "" : substr($2, 3); next }
      /^@@ / {
        split($3, a, ","); ln = substr(a[1], 2) + 0; n = (a[2] == "") ? 1 : a[2] + 0
        if (n == 0 && f != "") print f "\t" (ln > 0 ? ln : 1) "\t" ln + 1
        next
      }
      /^\+/ { if (f != "" && substr($0, 2) !~ /^[ \t]*(\/\/.*)?$/) print f "\t" ln "\t" ln; ln++ }
    ' >"$changed"
    # A changed test file puts its whole package under test, one that moved
    # or went too.
    tests=0
    git diff --no-renames --name-only "$from" HEAD -- '*_test.go' >"$work/tests"
    while IFS= read -r t; do
      tests=$((tests + 1))
      [[ -n $t ]] || continue
      for f in "$(dirname "$t")"/*.go; do
        [[ -e $f && $f != *_test.go ]] && printf '%s\t*\n' "$f" >>"$changed"
      done
    done <"$work/tests"
    roots=()
    if [[ -s $changed ]]; then
      gate -mode pr -min "$min" -changed "$changed" -plan >"$work/roots"
      while IFS= read -r r; do roots+=("$r"); done <"$work/roots"
    fi
    if [[ ${#roots[@]} -eq 0 ]]; then
      echo "mutation: the change touches no in-scope code ($scope); nothing to mutate"
      printf '## Mutation testing, pr mode\n\nThe change touches no in-scope code; nothing was mutated.\n' >"$report"
      exit 0
    fi
    flags=(-mode pr -min "$min" -changed "$changed")
    if [[ $tests -gt 0 ]]; then
      git worktree add --detach --quiet "$work/base" "$from"
      for r in "${roots[@]}"; do
        if [[ -d $work/base/$r ]]; then
          out=$work/base-$(tr / _ <<<"$r").json
          echo "mutation: $r at the base"
          (cd "$work/base" && mutate "$out" "./$r")
          flags+=(-baseline "$r=$out")
        fi
      done
    fi
    ;;
  full)
    report=${2:-mutation-report.md}
    if ! planned=$(gate -mode full -min 70 -plan -shard 1/1); then
      exit 2
    fi
    args=()
    while IFS=$'\t' read -r name _; do
      args+=("$name=$work/$name.json")
    done <<<"$planned"
    while IFS= read -r line; do
      mutate_unit "$work" "$line"
    done <<<"$planned"
    gate -mode full -min 70 -report "$report" "${args[@]}"
    exit $?
    ;;
  select)
    base=${2:-}
    dir=${3:-}
    reports=${4:-}
    if [[ -z $base || -z $dir || ( $base == full && -n $reports ) || ( $base != full && ! -d $reports ) ]]; then
      echo "$usage" >&2
      exit 2
    fi
    mkdir -p "$dir/kept"
    rm -f "$dir/only.txt" "$dir/kept/"*.json
    unset MUTATION_ONLY
    if [[ $base != full ]]; then
      picked=$(affected "$base")
      if [[ $picked != '*' ]]; then
        planned=$(gate -mode full -min 70 -plan -shard 1/1)
        # A package with a unit that left no report, or two, is run again as a whole.
        while IFS=$'\t' read -r name d _; do
          if [[ $(find "$reports" -type f -name "$name.json" | wc -l) -ne 1 ]]; then picked+=$'\n'$d; fi
        done <<<"$planned"
        sed '/^$/d' <<<"$picked" | sort -u >"$dir/only.txt"
        if [[ ! -s $dir/only.txt ]]; then
          echo "mutation: nothing changed since $base and every unit has its report, so the finding stands: repair it, or start a whole night" >&2
          exit 1
        fi
        while IFS=$'\t' read -r name d _; do
          if grep -qxF "$d" "$dir/only.txt"; then continue; fi
          f=$(find "$reports" -type f -name "$name.json")
          cp "$f" "$dir/kept/$name.json"
        done <<<"$planned"
        export MUTATION_ONLY=$dir/only.txt
      fi
    fi
    count=$(gate -mode full -min 70 -plan -budget 420)
    shards=$(jq -nc --argjson n "$count" '[range(1; $n + 1)]')
    GOBIN=$(cd "$dir" && pwd) go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0
    echo "count=$count"
    echo "shards=$shards"
    if [[ -n ${MUTATION_ONLY:-} ]]; then
      echo "mutation: repeats $base: $(wc -l <"$MUTATION_ONLY" | tr -d ' ') package(s), $count shard(s): $(tr '\n' ' ' <"$MUTATION_ONLY")" >&2
    else
      echo "mutation: every package, $count shard(s)" >&2
    fi
    exit 0
    ;;
  shard)
    spec=${2:-}
    out=${3:-}
    if [[ -z $spec || -z $out ]]; then
      echo "$usage" >&2
      exit 2
    fi
    # mutgate refuses a bad K/N and an empty shard with exit 2, before anything is mutated.
    if ! planned=$(gate -mode full -min 70 -plan -shard "$spec"); then
      exit 2
    fi
    mkdir -p "$out"
    echo "mutation: shard $spec: $(wc -l <<<"$planned" | tr -d ' ') unit(s)"
    while IFS= read -r line; do
      mutate_unit "$out" "$line"
    done <<<"$planned"
    exit 0
    ;;
  gather)
    dir=${2:-}
    report=${3:-mutation-report.md}
    since=${4:-}
    min=70
    if [[ -z $dir || ! -d $dir ]]; then
      echo "$usage" >&2
      exit 2
    fi
    code=0
    judge "$dir" "$report" "$min" || code=$?
    [[ $code -le 1 && -n $since ]] || exit "$code"
    # What changed since the last night that passed is held to the minimum by itself, from the same reports: a changed
    # package below it would not show in the score of all of them, and the next night counts from here. Only the packages with
    # a changed file of their own: a sound one that depends on them would hide them again.
    if ! picked=$(own "$since"); then
      echo "mutation: what changed since $since cannot be told" >&2
      exit 2
    fi
    if [[ -n $picked ]]; then
      printf '%s\n' "$picked" >"$work/changed-only"
      change=0
      MUTATION_ONLY=$work/changed-only judge "$dir" "$work/change.md" "$min" || change=$?
      { printf '\n# What changed since %s, by itself: %s\n\n' "$since" "$(paste -s -d ' ' - <<<"$picked")"; cat "$work/change.md"; } >>"$report"
      if [[ $change -gt $code ]]; then code=$change; fi
    else
      printf '\nSince %s no package under test changed.\n' "$since" >>"$report"
    fi
    exit "$code"
    ;;
  *)
    echo "$usage" >&2
    exit 2
    ;;
esac

args=()
for r in "${roots[@]}"; do
  out=$work/$(tr / _ <<<"$r").json
  echo "mutation: $r"
  mutate "$out" "./$r"
  args+=("$r=$out")
done
gate "${flags[@]}" -report "$report" "${args[@]}"
