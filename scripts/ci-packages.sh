#!/usr/bin/env bash
# Print the Go packages one CI test machine runs: scripts/ci-packages.sh screens|mcp|store|upgrade|other [build flags]
# Windows is slower, and runs "store" as "store-internal" and "store-tests".
# "other" is everything the named groups leave out, so a new package is always tested.
set -euo pipefail
group=$1
shift
screens='/internal/desktop/'
mcp='/internal/mcp(/|$)'
store='/internal/store(/|$)'
store_tests='/internal/store/tests(/|$)'
# The upgrade comparison is slow with the race detector, so it does not share a machine.
upgrade='/internal/testenv/upgrade(/|$)'
packages=$(go list "$@" ./...)
case $group in
screens) grep -E "$screens" <<<"$packages" ;;
mcp) grep -E "$mcp" <<<"$packages" ;;
store) grep -E "$store" <<<"$packages" ;;
store-internal) grep -E "$store" <<<"$packages" | grep -vE "$store_tests" ;;
store-tests) grep -E "$store_tests" <<<"$packages" ;;
upgrade) grep -E "$upgrade" <<<"$packages" ;;
other) grep -vE "$screens|$mcp|$store|$upgrade" <<<"$packages" ;;
*)
  echo "unknown group: $group" >&2
  exit 1
  ;;
esac
