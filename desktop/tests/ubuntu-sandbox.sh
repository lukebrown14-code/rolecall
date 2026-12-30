#!/bin/sh
# Run on a disposable Ubuntu 24.04 machine with sudo and Xvfb.
set -eu
cd "$(dirname "$0")/../.."

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM
ulimit -c 0

kernel=/proc/sys/kernel/apparmor_restrict_unprivileged_userns
. /etc/os-release
printf '%s, kernel %s, AppArmor userns restriction %s\n' "$PRETTY_NAME" "$(uname -r)" "$(cat "$kernel")"
test "$ID:$VERSION_ID:$(cat "$kernel")" = ubuntu:24.04:1
printf 'Graphics devices: '
if [ -d /dev/dri ]; then ls /dev/dri; else printf 'no /dev/dri\n'; fi

desktop/tests/package-deb.sh "$scratch/rolecall-506.deb"
sudo apt-get install -y "$scratch/rolecall-506.deb"
test "$(cat "$kernel")" = 1
sudo -n awk '$1 == "rolecall-506" {print; found=1} END {exit !found}' /sys/kernel/security/apparmor/profiles

status=0
xvfb-run -a -s '-screen 0 1440x1000x24' python3 desktop/tests/idle-memory.py "$scratch" || status=$?
sudo apt-get purge -y rolecall-506
test "$(cat "$kernel")" = 1
sudo -n awk '$1 == "rolecall-506" {found=1} END {exit found}' /sys/kernel/security/apparmor/profiles
exit "$status"
