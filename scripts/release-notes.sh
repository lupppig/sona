#!/bin/sh
# Prints the CHANGELOG.md section for a release, for the GitHub release
# body. Fails if the changelog has no section for it.
#
# Usage: scripts/release-notes.sh v0.1.0
set -eu

tag=${1:?usage: $0 <tag>}
notes=$(awk -v v="${tag#v}" '
	/^## \[/ { if (on) exit; on = index($0, "[" v "]") > 0; next }
	/^\[.*\]: / { next }
	on
' CHANGELOG.md)
if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
	echo "CHANGELOG.md has no section for $tag" >&2
	exit 1
fi
printf '%s\n' "$notes"
