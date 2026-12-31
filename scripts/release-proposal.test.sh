#!/usr/bin/env bash
# release-proposal.test.sh: the self-test of scripts/release-proposal.sh, in a
# repository of its own with stand-ins for scripts/ci-gate.sh and gh. No network.
# What is no proof is a no, and a no is the whole CI: each case but the first
# must not say release=true.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
S=$here/release-proposal.sh
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pass=0; fail=0
check() { if [[ $2 -eq 0 ]]; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "  ✗ $1"; sed 's/^/      /' "$T/out" "$T/err"; fi; }
cat > "$T/gate" <<'G'
#!/usr/bin/env bash
echo "$1" > "$T/asked"
[[ -z ${GATE_REFUSES:-} ]] || exit 1
echo "run=${GATE_RUN-7}" >> "$GITHUB_OUTPUT"
G
cat > "$T/gh" <<'G'
#!/usr/bin/env bash
[[ -z ${GH_FAILS:-} ]] || exit 1
jq -r "$4" <<<"${ARTIFACTS}"
G
chmod +x "$T/gate" "$T/gh"
export T CI_GATE=$T/gate GH=$T/gh GH_REPO=o/r
export ARTIFACTS='{"artifacts":[{"name":"coverage","expired":false},{"name":"coverage-offsite","expired":false},{"name":"coverage-a11y-runner","expired":false},{"name":"other","expired":false}]}'
cd "$T" && mkdir repo && cd repo || exit 2
g() { git -c user.name=t -c user.email=t@example.org -c commit.gpgsign=false -c core.hooksPath=/dev/null "$@"; }
g init -q
echo 1.0.0 > version.txt; echo '# Changelog' > CHANGELOG.md; echo '{".":"1.0.0"}' > .release-please-manifest.json; echo 'package a' > a.go; mkdir docs; echo 1.0.0 > docs/version.txt
g add -A; g commit -qm base; base=$(g rev-parse HEAD)
release() { echo 1.0.1 > version.txt; echo '## 1.0.1' >> CHANGELOG.md; echo '{".":"1.0.1"}' > .release-please-manifest.json; }
# try MODE: commits the tree, asks, and goes back to the base.
try() {
  g add -A; g commit -qm change --allow-empty
  bash "$S" "$1" "$base" HEAD > "$T/out" 2> "$T/err"; code=$?
  g reset -q --hard "$base"; g clean -qfd
}
yes() { [[ $code = 0 && $(cat "$T/out") = $'release=true\nrun=7' ]]; }
no() { [[ $code = 0 && $(cat "$T/out") = release=false ]]; }

release; try prove; yes && [[ $(cat "$T/asked") = "$base" ]]; check "the three files on a tested base: a proposal, and the gate was asked for the base" $?
echo 1.0.1 > version.txt; try prove; yes; check "version.txt alone too" $?
release; try files; [[ $code = 0 ]]; check "files says yes" $?
release; echo '// x' >> a.go; try prove; no && grep -q 'a.go' "$T/err"; check "one more file: no, by name" $?
release; echo '// x' >> a.go; try files; [[ $code = 1 ]]; check "…and files says no" $?
release; echo 2 > docs/version.txt; try prove; no; check "a file of the same name elsewhere: no" $?
release; echo x > new.txt; try prove; no; check "a new file: no" $?
release; rm a.go; try prove; no; check "a removed file: no" $?
release; rm CHANGELOG.md; try prove; no; check "one of the three removed: no" $?
release; chmod +x version.txt; try prove; no; check "one made executable: no" $?
release; rm CHANGELOG.md; ln -s a.go CHANGELOG.md; try prove; no; check "one made a link: no" $?
release; mv CHANGELOG.md docs/CHANGELOG.md; try prove; no; check "one moved: no" $?
echo x >> CHANGELOG.md; try prove; no; check "without version.txt: no" $?
try prove; no; check "nothing changed: no" $?
export GATE_REFUSES=1; release; try prove; no && grep -q 'CI has not passed' "$T/err"; check "a base CI has not passed: no" $?; unset GATE_REFUSES
export GATE_RUN=; release; try prove; no; check "a run that is not known: no" $?; unset GATE_RUN
export GH_FAILS=1; release; try prove; no; check "artifacts that cannot be read: no" $?; unset GH_FAILS
ARTIFACTS=${ARTIFACTS/false/true}; release; try prove; no; check "coverage that is gone: no" $?
bash "$S" prove no-such-ref HEAD > "$T/out" 2> "$T/err"; code=$?; no; check "a base that is no commit: no" $?
bash "$S" prove "$base" > "$T/out" 2> "$T/err"; [[ $? = 2 && ! -s $T/out ]]; check "a missing argument is a wrong call" $?
bash "$S" other "$base" HEAD > "$T/out" 2> "$T/err"; [[ $? = 2 ]]; check "another word is a wrong call" $?

echo "release-proposal.test.sh: $pass passed, $fail failed"
[[ $fail -eq 0 && $pass -ge 21 ]]
