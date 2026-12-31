#!/usr/bin/env bash
# mutation.test.sh
#
# The self-test of what scripts/mutation.sh select picks (TST-002): the
# packages that changed since the base and those that depend on one, a full run
# when the tool changed, and an error, never a shorter list, when the base or a
# package's dependencies cannot be read. A list that is too short is a green
# gate over nothing. It runs in a repository of its own with a stub for go:
# nothing is built or mutated.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
pass=0 fail=0

# The stub: three packages in scope (a, b, c), b depends on a. mutgate's plan
# is one unit a package, its count the packages picked.
mkdir -p "$tmp/bin"
cat >"$tmp/bin/go" <<'STUB'
#!/usr/bin/env bash
case "$*" in
  "list -m") echo example.org/m ;;
  "list -deps "*)
    d=${*: -1}
    if [[ ${STUB_DEPS_FAIL:-} == "$d" ]]; then
      echo "stub: no dependencies of $d" >&2
      exit 1
    fi
    echo "example.org/m/${d#./}"
    if [[ $d == ./internal/domain/b ]]; then echo example.org/m/internal/domain/a; fi
    ;;
  *" -shard 1/1")
    f=$(sed -nE 's/.* -only ([^ ]+) .*/\1/p' <<<"$*")
    for p in a b c; do
      if [[ -n $f ]] && ! grep -qxF "internal/domain/$p" "$f"; then continue; fi
      printf 'u_%s\tinternal/domain/%s\t-E\t/\n' "$p" "$p"
    done
    ;;
  *" -report "*)
    # One line a gate: the units it is given. Red for a unit of RED, in any gate or (RED_ALONE) without the others.
    units=$(grep -oE ' u_[a-c]=' <<<"$*" | tr -d ' =' | paste -s -d , -)
    echo "$units" >>"$GATES"
    f=$(sed -E 's/.* -report ([^ ]+) .*/\1/' <<<"$*")
    echo "gate of $units" >"$f"
    if [[ -n ${RED:-} && $units == *"$RED"* ]] || [[ -n ${RED_ALONE:-} && $units == "$RED_ALONE" ]]; then exit 1; fi
    ;;
  *" -only "*)
    f=$(sed -E 's/.* -only ([^ ]+) .*/\1/' <<<"$*")
    wc -l <"$f" | tr -d ' '
    ;;
  *" -plan -budget "*) echo 3 ;;
  install*) ;;
  *)
    echo "stub: unexpected go $*" >&2
    exit 3
    ;;
esac
STUB
chmod +x "$tmp/bin/go"

repo=$tmp/repo
mkdir -p "$repo/scripts" "$repo/test/mutation"
cp "$here/mutation.sh" "$repo/scripts/"
cd "$repo" || exit 2
g() { git -c user.name=t -c user.email=t@example.org -c commit.gpgsign=false -c core.hooksPath=/dev/null "$@"; }
g init -q
for p in a b c; do
  mkdir -p "internal/domain/$p"
  printf 'package %s\n' "$p" >"internal/domain/$p/$p.go"
  printf 'package %s\n\n// The test of %s, long enough to be found again as a rename.\n' "$p" "$p" >"internal/domain/$p/${p}_test.go"
done
printf '# scope\n' >test/mutation/scope.tsv
printf '# equivalent\n' >test/mutation/equivalent.tsv
g add -A
g commit -qm base
base=$(g rev-parse HEAD)

# try WHAT CODE PICKED [BASE]: select since BASE (default the first commit)
# exits CODE and picks PICKED ("*" is every package); the tree goes back. REPORTS
# names the units that left a report in the red night; KEPT is what the plan kept.
REPORTS="a b c"
try() {
  local what=$1 code=$2 want=$3 since=${4:-$base} got=0 picked
  if [[ -n $(g status --porcelain) ]]; then
    g add -A
    g commit -qm change
  fi
  rm -rf "$tmp/plan" "$tmp/reports"
  mkdir -p "$tmp/reports"
  for u in $REPORTS; do mkdir -p "$tmp/reports/shard-$u" && echo "{}" >"$tmp/reports/shard-$u/u_${u%2}.json"; done
  PATH=$tmp/bin:$PATH bash scripts/mutation.sh select "$since" "$tmp/plan" "$tmp/reports" >"$tmp/out" 2>"$tmp/err" || got=$?
  if [[ $got -ne 0 ]]; then
    picked=$(grep -c '^count=' "$tmp/out")
    if [[ $picked == 0 ]]; then picked=""; fi
    got=1
  elif [[ -f $tmp/plan/only.txt ]]; then
    picked=$(tr '\n' ' ' <"$tmp/plan/only.txt" | sed 's/ $//; s#internal/domain/##g')
  else
    picked='*'
  fi
  KEPT=$(cd "$tmp/plan/kept" 2>/dev/null && for f in *.json; do [[ -e $f ]] && printf '%s ' "${f%.json}"; done)
  if [[ $got -eq $code && $picked == "$want" ]]; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    echo "FAIL: $what: exit $got and '$picked', not $code and '$want'" >&2
    cat "$tmp/out" "$tmp/err" >&2
  fi
  g reset -q --hard "$base"
}

is() { if [[ $2 == "$3" ]]; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: $1: '$2', not '$3'" >&2; fi; }

try "nothing changed and nothing missing: the finding stands" 1 ""
echo 'var X = 1' >>internal/domain/c/c.go
try "a changed file selects its package" 0 "c"
is "the reports of the others are kept" "$KEPT" "u_a u_b "
REPORTS="a c"
try "a unit that left no report is run again" 0 "b"
is "the others are kept" "$KEPT" "u_a u_c "
REPORTS="a b b2 c"
try "a unit with two reports is run again" 0 "b"
REPORTS="a b c"
echo 'var X = 1' >>internal/domain/a/a.go
try "and the package that depends on it" 0 "a b"
echo '// more' >>internal/domain/a/a_test.go
try "a changed test selects its package alone" 0 "a"
printf 'internal/domain/c/c.go:1:1 X\tthe same\n' >>test/mutation/equivalent.tsv
try "a changed equivalent row selects its package" 0 "c"
echo '# more' >>test/mutation/scope.tsv
try "a changed scope is a full run" 0 "*"

echo '1' >>test/mutation/cost.tsv
try "a changed cost table is a full run" 0 "*"
is "a full run keeps nothing" "$KEPT" ""
if PATH=$tmp/bin:$PATH bash scripts/mutation.sh select "$base" "$tmp/plan" >/dev/null 2>&1; then got=0; else got=$?; fi
is "a repeat without the reports is a wrong call" "$got" 2
if PATH=$tmp/bin:$PATH bash scripts/mutation.sh select full "$tmp/plan" >/dev/null 2>&1; then got=0; else got=$?; fi
is "full needs none" "$got" 0

# A moved file changes the package it left.
mkdir -p internal/domain/other
g mv internal/domain/c/c_test.go internal/domain/other/c_test.go
try "a test moved out of its package selects the package" 0 "c"
mkdir -p internal/domain/other
g mv internal/domain/a/a.go internal/domain/other/a.go
try "a file moved out of its package selects the package and its dependants" 0 "a b"

# What cannot be read is an error and gives no count.
try "an unreadable base" 1 "" no-such-ref
export STUB_DEPS_FAIL=./internal/domain/b
echo 'var X = 1' >>internal/domain/a/a.go
try "dependencies that cannot be listed" 1 ""
unset STUB_DEPS_FAIL

# The rule does not hang on the bash that runs it: without inherit_errexit the
# same two are errors (macOS has bash 3.2).
sed -i.bak 's/^shopt -s inherit_errexit.*/:/' scripts/mutation.sh && rm scripts/mutation.sh.bak
g add -A
g commit -qm "no inherit_errexit"
base=$(g rev-parse HEAD)
try "an unreadable base, on an old bash" 1 "" no-such-ref
export STUB_DEPS_FAIL=./internal/domain/b
echo 'var X = 1' >>internal/domain/a/a.go
try "dependencies that cannot be listed, on an old bash" 1 ""
unset STUB_DEPS_FAIL

# gather holds what changed since SINCE to the minimum by itself. The stand-in gate counts its calls and is red for the
# packages named in RED, with -only alone.
judged() {
  local want=$1 calls=$2; shift 2
  : >"$tmp/gates"
  code=0
  PATH=$tmp/bin:$PATH GATES=$tmp/gates bash scripts/mutation.sh gather "$tmp/reports" "$tmp/report.md" "$@" >/dev/null 2>"$tmp/err" || code=$?
  is "gather $*: exit" "$code" "$want"
  is "gather $*: the packages judged" "$(paste -s -d ' ' "$tmp/gates")" "$calls"
}
mkdir -p "$tmp/reports/s1" "$tmp/reports/s2"
rm -rf "$tmp/reports"; mkdir -p "$tmp/reports/s1" "$tmp/reports/s2"
touch "$tmp/reports/s1/u_a.json" "$tmp/reports/s1/u_b.json" "$tmp/reports/s2/u_c.json"
judged 0 "u_a,u_b,u_c"
judged 0 "u_a,u_b,u_c" "$(g rev-parse HEAD)"
echo 'var Y = 1' >>internal/domain/c/c.go
g add -A; g commit -qm "c changes"
judged 0 "u_a,u_b,u_c u_c" "$base"
is "the report holds both" "$(grep -c '^gate of' "$tmp/report.md") $(grep -c 'by itself: internal/domain/c' "$tmp/report.md")" "2 1"
export RED_ALONE=u_c
judged 1 "u_a,u_b,u_c u_c" "$base"
judged 0 "u_a,u_b,u_c"
unset RED_ALONE
echo 'module y' >>go.mod
g add -A; g commit -qm "go.mod changes too"
export RED_ALONE=u_c
judged 1 "u_a,u_b,u_c u_c" "$base" # a change that moves every mutant hides no package
unset RED_ALONE
judged 0 "u_a,u_b,u_c" "$(g rev-parse HEAD~1)"
echo 'var Y = 1' >>internal/domain/a/a.go
g add -A; g commit -qm "a changes, and b depends on it"
judged 0 "u_a,u_b,u_c u_a" "$(g rev-parse HEAD~1)"
g reset -q --hard HEAD~1
export RED=u_a
judged 1 "u_a,u_b,u_c u_c" "$base"
unset RED
judged 2 "u_a,u_b,u_c" no-such-ref
rm "$tmp/reports/s2/u_c.json"
judged 2 "" "$base"
echo "mutation.test.sh: $pass passed, $fail failed"
[[ $fail -eq 0 ]]
