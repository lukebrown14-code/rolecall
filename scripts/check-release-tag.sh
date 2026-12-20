#!/bin/sh
# Refuse to release a tag that is not a version or does not point at a commit on main.
# Usage: scripts/check-release-tag.sh TAG [MAIN_REF]   (MAIN_REF defaults to origin/main)
set -eu

tag=${1:?usage: check-release-tag.sh TAG [MAIN_REF]}
main_ref=${2:-origin/main}

if ! printf '%s\n' "$tag" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$'; then
	echo "release tag $tag is not vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH-PRERELEASE" >&2
	exit 1
fi

commit=$(git rev-parse "$tag^{commit}")
if ! git merge-base --is-ancestor "$commit" "$main_ref"; then
	echo "release tag $tag points at $commit, which is not on $main_ref; merge to main first" >&2
	exit 1
fi

echo "release tag $tag points at $commit on $main_ref"
