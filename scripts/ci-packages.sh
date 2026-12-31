#!/usr/bin/env bash
# Print the Go packages one CI test machine runs: scripts/ci-packages.sh screens|store|other [build flags]
# "other" is everything the named groups leave out, so a new package is always tested.
set -euo pipefail
group=$1
shift
screens='/internal/desktop/'
store='/internal/store(/|$)'
packages=$(go list "$@" ./...)
case $group in
screens) grep -E "$screens" <<<"$packages" ;;
store) grep -E "$store" <<<"$packages" ;;
other) grep -vE "$screens|$store" <<<"$packages" ;;
*)
  echo "unknown group: $group" >&2
  exit 1
  ;;
esac
