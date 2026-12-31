#!/usr/bin/env bash
# Refuse to publish a folder unless it is exactly the release its checksums.txt describes:
# every platform's archive with its SBOM, no other file, and every file unchanged.
# Usage: scripts/check-release-files.sh DIR
set -euo pipefail
export LC_ALL=C
cd "${1:?usage: check-release-files.sh DIR}"

# A new download must be added here, or the release stops.
archives="
rolecall_linux_amd64.tar.gz
rolecall_linux_arm64.tar.gz
rolecall_macos_universal.dmg
rolecall_nogui_darwin_amd64.tar.gz
rolecall_nogui_darwin_arm64.tar.gz
rolecall_nogui_linux_amd64.tar.gz
rolecall_nogui_linux_arm64.tar.gz
"
expected=$(for archive in $archives; do printf '%s\n' "$archive" "$archive.sbom.json"; done | sort)
listed=$(sed 's/^[0-9a-f]*  //' checksums.txt | sort)
present=$(find . -mindepth 1 ! -path ./checksums.txt ! -path ./checksums.txt.sig | sed 's|^\./||' | sort)

odd=$(find . -mindepth 1 \( ! -type f -o -links +1 \))
if [ -n "$odd" ]; then
	echo "not an ordinary file: $odd" >&2
	exit 1
fi
for found in listed present; do
	if [ "${!found}" != "$expected" ]; then
		echo "the files $found are not the expected release files:" >&2
		diff <(echo "$expected") <(echo "${!found}") >&2 || true
		exit 1
	fi
done
sha256sum --check --strict checksums.txt
