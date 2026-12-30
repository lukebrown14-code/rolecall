#!/bin/sh
# Refuse to release while an open issue has the release-blocker label.
# Usage: scripts/check-release-blockers.sh   (needs gh, signed in or with GH_TOKEN)
set -eu

label=release-blocker

# A search for a label that does not exist finds nothing, which would look like "no blockers".
if ! gh label list --search "$label" --json name --jq '.[].name' | grep -qx "$label"; then
	echo "could not find the $label label on GitHub, so nothing was checked" >&2
	exit 1
fi

open=$(gh issue list --label "$label" --state open --limit 100 --json number,title --jq '.[] | "#\(.number) \(.title)"')
if [ -n "$open" ]; then
	echo "open $label issues; close each one, or remove its label if the Owner agrees to release without it:" >&2
	echo "$open" >&2
	exit 1
fi

echo "no open $label issues"
