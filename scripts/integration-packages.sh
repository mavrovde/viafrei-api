#!/usr/bin/env bash
# integration-packages.sh
#
# Prints the import paths of the packages that hold integration tests: those
# with a file only the integration build tag compiles. The other packages hold
# the same tests with and without it, and the unit job runs those, so running
# them again beside PostGIS proved nothing twice (ci.yml, job integration-shard;
# the input of internal/testkit/shardplan). No package is a failure, not an
# empty run.
set -euo pipefail

cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# shellcheck disable=SC2016 # the dollars are go list's template
files='{{$p := .ImportPath}}{{range .GoFiles}}{{$p}} {{.}}{{"\n"}}{{end}}{{range .TestGoFiles}}{{$p}} {{.}}{{"\n"}}{{end}}{{range .XTestGoFiles}}{{$p}} {{.}}{{"\n"}}{{end}}'
go list -f "$files" ./... | sort >"$work/plain"
go list -tags integration -f "$files" ./... | sort >"$work/tagged"
comm -13 "$work/plain" "$work/tagged" | cut -d' ' -f1 | uniq | grep .
