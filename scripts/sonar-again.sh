#!/usr/bin/env bash
# sonar-again.sh: the SonarCloud analysis once more, after the scan action failed (its step carries on after an error).
#
# The action installed the scanner and put it on the PATH. This runs it up to SONAR_TRIES times (3), SONAR_PAUSE seconds
# (30) apart and longer each time. What the scanner says decides:
#   - the analysis is made: exit 0;
#   - the outside service does not answer (a 5xx, a 429, no connection), each time: "not reachable" in the summary and
#     exit 0. Our own tests are the proof of the code; SonarCloud's verdict is a check of its own on the pull request,
#     and without an analysis it says nothing there;
#   - anything else is a fault of ours (a wrong setting, a missing report, a refused token): exit 1, at once.
# Read from the first ERROR line of the scanner on: a connection lost and made again before it is no reason. A fault of
# ours that is named there wins over a service that did not answer, and a failure without an ERROR line is ours.
# Exit 2: a wrong setting of this script.
set -uo pipefail

tries=${SONAR_TRIES:-3} pause=${SONAR_PAUSE:-30}
[[ $tries =~ ^[1-9]$ && $pause =~ ^[0-9]{1,3}$ ]] || { echo "sonar-again.sh: SONAR_TRIES is 1 to 9, SONAR_PAUSE is seconds" >&2; exit 2; }
log=$(mktemp)
trap 'rm -f "$log"' EXIT

unreachable() { # what did not answer
  echo "::warning::SonarCloud is not reachable ($1): no analysis of this commit"
  echo "SonarCloud is not reachable ($1): no analysis of this commit. The tests of this run are not affected." >> "${GITHUB_STEP_SUMMARY:-/dev/null}"
  exit 0
}

if ! command -v sonar-scanner > /dev/null; then
  # not installed: the place it is downloaded from does not answer, or the action refused what it got
  curl -fsSI --max-time 20 --retry 3 -o /dev/null https://binaries.sonarsource.com/ || unreachable "its scanner could not be downloaded"
  echo "::error::the scan action did not install the scanner (its step above says why)"
  exit 1
fi

away='failed with HTTP (5[0-9]{2}|429)|HTTP code (5[0-9]{2}|429)|(SocketTimeout|Connect|ConnectTimeout|HttpTimeout|HttpConnectTimeout|UnknownHost|NoRouteToHost|SSLHandshake)Exception|Connection (reset|refused|timed out)|Read timed out|unexpected end of stream'
ours='(failed with HTTP|HTTP code) (401|403|404)|Not authorized|Could not find|QUALITY GATE STATUS: FAILED'
for ((i = 1; ; i++)); do
  sonar-scanner -Dsonar.projectBaseDir=. 2>&1 | tee "$log" && exit 0
  errors=$(sed -nE '/^([0-9:.]+ +)?ERROR /,$p' "$log")
  why=$(grep -oE "$away" <<<"$errors" | tail -n 1)
  if [[ -z $why ]] || grep -qE "$ours" <<<"$errors"; then
    echo "::error::the SonarCloud analysis failed, and not because SonarCloud did not answer (the lines above say why)"
    exit 1
  fi
  (( i < tries )) || break
  echo "SonarCloud did not answer ($why), try $i of $tries; again in $pause s"
  sleep "$pause"
  pause=$((pause * 2))
done
unreachable "$why, $tries times"
