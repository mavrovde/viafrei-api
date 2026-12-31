#!/usr/bin/env bash
# The self-test of again.sh, and of sonar-again.sh where the repository has one. Offline: every command is a stand-in.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
passed=0 failed=0
is() { # what, got, want
  local what=$1 got=$2 want=$3
  if [[ $got == "$want" ]]; then passed=$((passed + 1)); else failed=$((failed + 1)); printf 'FAIL %s: got %q, want %q\n' "$what" "$got" "$want"; fi
}
export AGAIN_PAUSE=0 SONAR_PAUSE=0 COUNT="$dir/count" GITHUB_STEP_SUMMARY="$dir/summary"

# A command that passes on its GREEN-th call, ends with CODE before it, and says SAY.
# shellcheck disable=SC2016 # the lines are the stand-in's, which expands them
stub() { # its name
  local file="$dir/bin/$1"
  printf '%s\n' '#!/usr/bin/env bash' 'n=$(($(< "$COUNT") + 1)); echo "$n" > "$COUNT"' 'printf "%s\n" "$SAY"' '(( n >= GREEN )) || exit "$CODE"' > "$file"
  chmod +x "$file"
}
mkdir "$dir/bin"
stub ask
export SAY=answer CODE=7 GREEN
run() { # GREEN, command...; "exit code, number of calls"
  GREEN=$1; shift
  echo 0 > "$COUNT"; : > "$GITHUB_STEP_SUMMARY"
  out=$(PATH="$dir/bin:$PATH" "$@" 2> "$dir/err"); local code=$?
  echo "$out" > "$dir/out"
  echo "$code $(< "$COUNT")"
}

is "a green try is not repeated" "$(run 1 "$here/again.sh" ask)" "0 1"
is "its output is the command's alone" "$(< "$dir/out")" answer
is "green on the third try" "$(run 3 "$here/again.sh" ask)" "0 3"
is "red three times keeps the command's code" "$(run 9 "$here/again.sh" ask)" "7 3"
is "and is an error" "$(grep -c '^::error::' "$dir/err")" 1
is "the number of tries is a setting" "$(AGAIN_TRIES=1 run 9 "$here/again.sh" ask)" "7 1"
is "no command is a wrong call" "$(run 1 "$here/again.sh")" "2 0"
is "a setting that is no number is a wrong call" "$(AGAIN_PAUSE=long run 1 "$here/again.sh" ask)" "2 0"
is "arguments with spaces stay whole" "$("$here/again.sh" printf '[%s]' 'a b' c)" "[a b][c]"

if [[ -f $here/sonar-again.sh ]]; then
  stub sonar-scanner
  CODE=3
  engine='17:09:01.828 ERROR Error during SonarScanner Engine execution'
  SAY="$engine"$'\n''Caused by: HttpResponseException: POST https://api.example.invalid/analyses failed with HTTP 502'
  is "SonarCloud answers on the second try" "$(run 2 "$here/sonar-again.sh")" "0 2"
  is "and nothing is said of it" "$(< "$GITHUB_STEP_SUMMARY")" ""
  is "SonarCloud never answers" "$(run 9 "$here/sonar-again.sh")" "0 3"
  is "and the summary says so" "$(grep -c 'not reachable (failed with HTTP 502, 3 times)' "$GITHUB_STEP_SUMMARY")" 1
  for why in "Unable to create analysis: HTTP code 503" "java.net.UnknownHostException: sonarcloud.io" "HTTP code 429" "Connection reset"; do
    SAY="$engine"$'\n'"Caused by: $why"
    is "no answer: $why" "$(run 9 "$here/sonar-again.sh")" "0 3"
  done
  for SAY in "ERROR Could not find the pullrequest with key '1'" "ERROR the report coverage/lcov.info is missing" "17:09:01.828 ERROR QUALITY GATE STATUS: FAILED" \
    "$engine"$'\n'"Caused by: HTTP code 401" "a failure that names no reason" ""; do
    is "a fault of ours: $SAY" "$(run 9 "$here/sonar-again.sh")" "1 1"
  done
  # both in one log
  SAY=$'17:09:00.100 WARN Connection reset, trying again\n17:09:00.200 INFO HTTP code 503\n17:09:01.828 ERROR the report coverage/lcov.info is missing'
  is "a warning of the network before a fault of ours" "$(run 9 "$here/sonar-again.sh")" "1 1"
  SAY="$engine"$'\nCaused by: HTTP code 503\nCaused by: failed with HTTP 401'
  is "no answer and a refused token" "$(run 9 "$here/sonar-again.sh")" "1 1"
  SAY=$'Connection reset\nHTTP code 503'
  is "no answer, but no ERROR line" "$(run 9 "$here/sonar-again.sh")" "1 1"
  rm "$dir/bin/sonar-scanner"
  # the tools the script needs, and no scanner
  for t in bash mktemp rm grep tee sleep; do ln -s "$(command -v "$t")" "$dir/bin/$t"; done
  bare() { stub curl; echo 0 > "$COUNT"; : > "$GITHUB_STEP_SUMMARY"; GREEN=$1 PATH="$dir/bin" bash "$here/sonar-again.sh" > /dev/null 2>&1; echo $?; }
  is "no scanner, and its place does not answer" "$(bare 9)" 0
  is "and the summary says so" "$(grep -c 'could not be downloaded' "$GITHUB_STEP_SUMMARY")" 1
  is "no scanner, though its place answers" "$(bare 1)" 1
fi

echo "again.test.sh: $passed passed, $failed failed"
[[ $failed -eq 0 ]]
