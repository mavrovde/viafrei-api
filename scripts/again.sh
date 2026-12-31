#!/usr/bin/env bash
# again.sh COMMAND [ARG...]: asks an outside service, and asks again when it does not answer.
#
# For one command that only reads, or that may safely be done twice: a pull, a signature, its verification. It runs up
# to AGAIN_TRIES times (3), with AGAIN_PAUSE seconds (10) before the second try and three times as many before the third.
# Never for a test: a test that is red once is a finding.
#
# Exit 0 as soon as a try passes, else the code of the last one; 2 on a wrong call. What it says itself goes to stderr.
set -uo pipefail

[[ $# -gt 0 ]] || { echo "usage: again.sh COMMAND [ARG...]" >&2; exit 2; }
tries=${AGAIN_TRIES:-3} pause=${AGAIN_PAUSE:-10}
[[ $tries =~ ^[1-9]$ && $pause =~ ^[0-9]{1,3}$ ]] || { echo "again.sh: AGAIN_TRIES is 1 to 9, AGAIN_PAUSE is seconds" >&2; exit 2; }

for ((i = 1; ; i++)); do
  "$@" && exit 0
  code=$?
  (( i < tries )) || break
  echo "again.sh: '$1' ended with $code (try $i of $tries), again in $pause s" >&2
  sleep "$pause"
  pause=$((pause * 3))
done
echo "::error::'$1' ended with $code, $tries times" >&2
exit "$code"
