#!/usr/bin/env bash
# compose-smoke.sh [ready]
#
# Compose smoke test: build and start the local stack, check /healthz, /readyz
# and /v1/meta, run a short Schemathesis pass against the running API, and
# tear the stack and its volume down on every exit path. With "ready" it leaves
# Schemathesis out (the pull request's run; the long one is the night's).
#
# It targets only the API container of this compose project, never a host on
# the internet: Schemathesis gets --url explicitly, because the servers entry
# of the OpenAPI document names production (TST-010).
#
# Passwords come from the environment or .env; when neither sets them, the
# script generates throwaway ones for this run.
set -euo pipefail

[[ $# -eq 0 || ( $# -eq 1 && $1 == ready ) ]] || { echo "usage: compose-smoke.sh [ready]" >&2; exit 2; }
mode=${1:-all}
cd "$(dirname "$0")/.."

SCHEMATHESIS_IMAGE="ghcr.io/schemathesis/schemathesis:4.31.1@sha256:e6d34d7defc8c8a5c7a684255648a43b169cfe0c1e51b2bae7c68c310f3b0ab7"
API_URL="${API_URL:-http://localhost:8080}"
# The health listener (liveness and readiness), which the public one does not serve.
HEALTH_URL="${HEALTH_URL:-http://localhost:8082}"
EXAMPLES="${SMOKE_MAX_EXAMPLES:-25}"
# The response-time check of the schema-driven fuzzing (TST-016): the 2 s
# deadline plus 50 ms. The nightly long run sets it; without it only the
# request timeout below holds.
MAX_RESPONSE_TIME="${SMOKE_MAX_RESPONSE_TIME:-}"
PROJECT=viafrei-api

# Only the stack this script starts is a target (TST-010).
[[ $API_URL =~ ^http://(localhost|127\.0\.0\.1|\[::1\]):[0-9]+$ ]] || { echo "FAIL: API_URL must be this machine's loopback, not $API_URL" >&2; exit 2; }
[[ $EXAMPLES =~ ^[1-9][0-9]*$ ]] || { echo "FAIL: SMOKE_MAX_EXAMPLES must be a positive count" >&2; exit 2; }
timing=()
if [[ -n $MAX_RESPONSE_TIME ]]; then
  [[ $MAX_RESPONSE_TIME =~ ^[0-9]+(\.[0-9]+)?$ ]] || { echo "FAIL: SMOKE_MAX_RESPONSE_TIME must be seconds, such as 2.05" >&2; exit 2; }
  timing=(--max-response-time "$MAX_RESPONSE_TIME")
fi

if [[ ! -f .env ]]; then
  export POSTGRES_PASSWORD="${POSTGRES_PASSWORD:-$(openssl rand -hex 16)}"
  export API_READER_PASSWORD="${API_READER_PASSWORD:-$(openssl rand -hex 16)}"
fi

# The fuzzer sends hundreds of keyless requests from one address, which the
# per-address limit (RATE-001) would answer with 429 after the first few, so
# the run would test the limiter and nothing else. It is switched off for this
# stack only; the unit and conformance tests prove the limit.
export VFAPI_RATELIMIT_ANON_RPS=0

checks=0
fail() { echo "FAIL: $*" >&2; exit 1; }
teardown() {
  local code=$?
  if [[ $code -ne 0 ]]; then docker compose logs --no-color --tail 80 || true; fi
  docker compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  exit "$code"
}
scripts/compose-guard.sh

trap teardown EXIT

docker compose up --detach --build --wait --wait-timeout 300

get() { curl --silent --show-error --fail-with-body --max-time 3 "$API_URL$1"; }
health() { curl --silent --show-error --fail-with-body --max-time 3 "$HEALTH_URL$1"; }

body=$(health /healthz) || fail "/healthz: $body"
[[ $(jq -r .status <<<"$body") == ok ]] || fail "/healthz said $body"
checks=$((checks + 1))

body=$(health /readyz) || fail "/readyz: $body"
[[ $(jq -r .status <<<"$body") == ready ]] || fail "/readyz said $body"
checks=$((checks + 1))

body=$(get /v1/meta) || fail "/v1/meta: $body"
# The read-contract version the service is built for (internal/dbcontract),
# which the database release must publish for /readyz to pass.
want=$(sed -n 's/^const ContractVersion = "\(.*\)"$/\1/p' internal/dbcontract/dbcontract.go)
[[ $want =~ ^[0-9]+\.[0-9]+$ ]] || fail "internal/dbcontract/dbcontract.go declares no ContractVersion"
got=$(jq -r .data.contractVersion <<<"$body")
[[ $got == "$want" ]] || fail "/v1/meta contractVersion $got, want $want"
[[ $(jq -r .data.apiVersion <<<"$body") != null ]] || fail "/v1/meta has no apiVersion: $body"
checks=$((checks + 1))

if [[ $mode == ready ]]; then
  echo "compose smoke: $checks of 3 checks passed (healthz, readyz, meta)"
  exit 0
fi

docker run --rm --network "${PROJECT}_frontend" "$SCHEMATHESIS_IMAGE" \
  run http://api:8080/v1/openapi.json --url http://api:8080 \
  --checks not_a_server_error,status_code_conformance,content_type_conformance,response_schema_conformance \
  --max-examples "$EXAMPLES" --request-timeout 2.05 ${timing[@]+"${timing[@]}"} --no-color
checks=$((checks + 1))

echo "compose smoke: $checks of 4 checks passed (healthz, readyz, meta, schemathesis with up to $EXAMPLES examples per operation${MAX_RESPONSE_TIME:+, every answer within $MAX_RESPONSE_TIME s})"
