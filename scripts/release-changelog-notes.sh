#!/usr/bin/env bash
# Prints the CHANGELOG.md block of one version: the lines after its
# heading "## [X.Y.Z]" up to the next "## [" heading, without the heading
# and without leading or trailing blank lines. The release page starts with
# it (release.yml, "Release page"). Fails when the file is unreadable, the
# version has no heading, or its block is empty.
# Usage: release-changelog-notes.sh <version> <changelog>
set -euo pipefail
if [[ $# -ne 2 || -z $1 ]]; then
  echo "usage: $0 <version> <changelog>" >&2; exit 2
fi
version=$1 changelog=$2
[[ -r $changelog ]] || { echo "$changelog: unreadable" >&2; exit 1; }
block=$(awk -v v="$version" '
  index($0, "## [") == 1 { if (on) exit; if (index($0, "## [" v "]") == 1) { on = 1; found = 1; next } }
  on { print }
  END { if (!found) exit 3 }
' "$changelog") || { echo "$changelog: no heading ## [$version]" >&2; exit 1; }
# Leading and trailing blank lines dropped; the block's own lines kept.
block=$(printf '%s\n' "$block" | awk 'NF { seen = 1 } seen' | awk '{ lines[NR] = $0 } NF { last = NR } END { for (i = 1; i <= last; i++) print lines[i] }')
[[ -n $block ]] || { echo "$changelog: the block of $version is empty" >&2; exit 1; }
printf '%s\n' "$block"
