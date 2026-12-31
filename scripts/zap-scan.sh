#!/usr/bin/env bash
# DAST: start the local compose stack and run the OWASP ZAP API scan against
# the API container, driven by the service's own OpenAPI document. Only the
# API container of this compose project is scanned (TST-010): ZAP reaches it
# by its compose name on the project network, and -O pins the target so the
# production servers entry of the document is never followed.
#
# A rule at FAIL level fails the run; WARN-level alerts are listed in the
# report and do not fail it. Per-rule decisions live in scripts/zap-rules.tsv.
# The HTML, JSON and SARIF reports are written to ./zap-report/.
#
# Exit 0 no rule at FAIL level fired, 1 one did or the stack did not start, 2 the
# scan could not be made: ZAP ended with an error of its own, or wrote no report
# or one that cannot be read. A rule that fired outranks a report without a SARIF form.
# The night takes a 2 for no finding (scripts/night.sh try).
set -euo pipefail

cd "$(dirname "$0")/.."

ZAP_IMAGE="mirror.gcr.io/zaproxy/zap-stable:20261016@sha256:5ccfff9a411743ab2615136a2edd7416bec9ce41572fa94e935df38c14adb2b6"
PROJECT=viafrei-api

if [[ ! -f .env ]]; then
  export POSTGRES_PASSWORD="${POSTGRES_PASSWORD:-$(openssl rand -hex 16)}"
  export API_READER_PASSWORD="${API_READER_PASSWORD:-$(openssl rand -hex 16)}"
fi

# The scanner sends hundreds of keyless requests from one address, which the
# per-address limit (RATE-001) would answer with 429 after the first few, so
# the run would test the limiter and nothing else. It is switched off for this
# stack only; the unit and conformance tests prove the limit.
export VFAPI_RATELIMIT_ANON_RPS=0

# shellcheck disable=SC2317,SC2329 # run by the EXIT trap (SC2317 before shellcheck 0.10, SC2329 after)
teardown() {
  local code=$?
  if [[ $code -ne 0 ]]; then docker compose logs --no-color --tail 80 || true; fi
  if [[ -n "${zap_cid:-}" ]]; then docker rm --force "$zap_cid" >/dev/null 2>&1 || true; fi
  docker compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  exit "$code"
}
trap teardown EXIT

docker compose up --detach --build --wait --wait-timeout 300 || { echo "FAIL: the stack did not start" >&2; exit 1; }

# No host directory is shared with the ZAP container (its user is not the
# runner's, and a world-writable mount is not an answer): the rules go in on
# stdin, the reports are copied out of the stopped container.
rm -rf zap-report
mkdir -p zap-report
zap_cid="${PROJECT}-zap-$$"

# -P: by itself the scan draws ZAP's port from 32768-61000, the range the kernel also gives to outgoing connections. ZAP
# binds it only after it has fetched its add-ons, and any connection of the container can hold it by then: ZAP then ends
# with "Address already in use", and the scan waits 600 s for it. 8090 is outside that range.
set +e
docker run --interactive --name "$zap_cid" --network "${PROJECT}_frontend" --entrypoint sh "$ZAP_IMAGE" -c \
  'mkdir -p /zap/wrk && cat >/zap/wrk/rules.tsv && exec zap-api-scan.py -P 8090 -t http://api:8080/v1/openapi.json -f openapi -O http://api:8080 -c rules.tsv -r zap.html -J zap.json -I' \
  <scripts/zap-rules.tsv
code=$?
set -e
docker cp "$zap_cid:/zap/wrk/." zap-report/ || true

[[ -s zap-report/zap.json ]] || { echo "FAIL: ZAP wrote no report (exit $code)" >&2; exit 2; }
alerts=$(jq '[.site[].alerts[]] | length' zap-report/zap.json) || { echo "FAIL: ZAP's report cannot be read, it may be cut off (exit $code)" >&2; exit 2; }
echo "zap: exit $code, $alerts alert type(s); report in zap-report/"
scripts/zap-sarif.sh zap-report/zap.json > zap-report/zap.sarif || { echo "FAIL: ZAP's report has no SARIF form (exit $code)" >&2; [[ $code -eq 1 ]] || exit 2; }
# zap-api-scan exits 1 when a FAIL-level rule fired (-I ignores warnings) and
# 3 on an internal error.
[[ $code -le 1 ]] || { echo "FAIL: ZAP ended with an error of its own (exit $code)" >&2; exit 2; }
exit "$code"
