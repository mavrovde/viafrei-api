#!/usr/bin/env bash
# Self-test of release-changelog-notes.sh on a fixture CHANGELOG: the
# version's block alone, its heading and the next version's left out, blank
# edges dropped, the last block read to the end; a missing version, a
# version that only prefixes another, an empty block and an unreadable file
# fail.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
s="$here/release-changelog-notes.sh"
t=$(mktemp -d); trap 'rm -rf "$t"' EXIT
fail=0
same() { # name want got
  if [[ $3 == "$2" ]]; then echo "ok   $1"; else printf 'FAIL %s:\n--- want\n%s\n--- got\n%s\n' "$1" "$2" "$3"; fail=1; fi
}
refused() { # name args...
  local n=$1; shift
  if bash "$s" "$@" >/dev/null 2>&1; then echo "FAIL $n passed"; fail=1; else echo "ok   $n fails"; fi
}
cat > "$t/CHANGELOG.md" <<'MD'
# Changelog

## [2.14.10](https://example.test/compare/v2.14.9...v2.14.10) (2026-12-20)

For the deployment: nothing.

## [2.14.1](https://example.test/compare/v2.14.0...v2.14.1) (2026-12-18)


For the deployment: set VFAPI_X=1.

### Fixed

* a board is read faster ([#338](https://example.test/issues/338))

## [2.14.0](https://example.test/compare/v2.13.0...v2.14.0) (2026-12-17)

## [2.13.0](https://example.test/compare/v2.12.0...v2.13.0) (2026-12-16)

### Added

* the last block, read to the end
MD
want=$'For the deployment: set VFAPI_X=1.\n\n### Fixed\n\n* a board is read faster ([#338](https://example.test/issues/338))'
same "the version's block alone" "$want" "$(bash "$s" 2.14.1 "$t/CHANGELOG.md")"
same "a longer version is its own" "For the deployment: nothing." "$(bash "$s" 2.14.10 "$t/CHANGELOG.md")"
same "the last block to the end" $'### Added\n\n* the last block, read to the end' "$(bash "$s" 2.13.0 "$t/CHANGELOG.md")"
refused "an empty block" 2.14.0 "$t/CHANGELOG.md"
refused "a missing version" 2.15.0 "$t/CHANGELOG.md"
refused "a version prefixing another" 2.14 "$t/CHANGELOG.md"
refused "an unreadable file" 2.14.1 "$t/none.md"
refused "no arguments"
exit $fail
