#!/usr/bin/env bash
# pull-stack.sh SCRIPT [COMPOSE_FILE...]
#
# Pulls what a night's stack needs before its script runs: the images the
# compose files name (compose.yaml, then each COMPOSE_FILE) and those SCRIPT
# pins itself (a line NAME_IMAGE="..."). A step of its own, so a registry that
# does not answer is seen as the machine's fault and not as a finding of the
# script (scripts/night.sh, BROKEN). It starts nothing and sets no password: the
# compose files only want their variables set.
#
# Exit 0 pulled, 1 a pull failed, 2 a wrong call.
set -euo pipefail

cd "$(dirname "$0")/.."
script=${1:-}
[[ -n $script && -f $script ]] || { echo "usage: pull-stack.sh SCRIPT [COMPOSE_FILE...]" >&2; exit 2; }
shift
files=(-f compose.yaml)
for f in "$@"; do files+=(-f "$f"); done
export POSTGRES_PASSWORD=unused API_READER_PASSWORD=unused API_ACCESS_PASSWORD=unused VFAPI_AUTH_PEPPER=unused
images=$(docker compose "${files[@]}" config --images | grep '@sha256:' | sort -u)
own=$(sed -nE 's/^[A-Z_]*IMAGE="([^"]+@sha256:[0-9a-f]{64})"$/\1/p' "$script")
[[ -n $images ]] || { echo "the compose files name no pinned image" >&2; exit 1; }
while IFS= read -r image; do
  [[ -z $image ]] || scripts/again.sh docker pull --quiet "$image"
done <<<"$images"$'\n'"$own"
