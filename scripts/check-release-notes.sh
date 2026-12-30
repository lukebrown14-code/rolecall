#!/bin/sh
# Refuse to release a version without Release notes the Owner has approved, and print the path of
# the notes file. A pre-release (v1.2.3-rc.1) uses the notes of its version (1.2.3).
# Usage: scripts/check-release-notes.sh TAG
set -eu

tag=${1:?usage: check-release-notes.sh TAG}
version=${tag#v}
version=${version%%-*}
notes=internal/desktop/screens/releasenotes/$version.md
cd "$(dirname "$0")/.."

if ! grep -q '[^[:space:]]' "$notes" 2>/dev/null; then
	echo "Release notes are missing: write $notes" >&2
	exit 1
fi

if grep -Eiq '^[[:space:]]*\*\*draft\*\*[[:space:]]*$' "$notes"; then
	echo "Release notes are a draft: $notes. Once the Owner approves them, delete the **Draft** line" >&2
	exit 1
fi

echo "$notes"
