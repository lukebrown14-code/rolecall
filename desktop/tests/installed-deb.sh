#!/bin/sh
# Run on a disposable Ubuntu 24.04 or later VM, as an ordinary user with sudo and Xvfb.
# Pass two real packages of the VM's architecture, in ascending version order.
set -eu

[ "$#" -eq 2 ] || { echo "usage: $0 OLD.deb NEW.deb" >&2; exit 2; }
old=$(realpath "$1")
new=$(realpath "$2")
cd "$(dirname "$0")/../.."
kernel=/proc/sys/kernel/apparmor_restrict_unprivileged_userns
profiles=/sys/kernel/security/apparmor/profiles
test "$(cat "$kernel")" = 1
test "$(id -u)" != 0
for deb in "$old" "$new"; do
    test "$(dpkg-deb -f "$deb" Package)" = rolecall
    test "$(dpkg-deb -f "$deb" Architecture)" = "$(dpkg --print-architecture)"
done
dpkg --compare-versions "$(dpkg-deb -f "$old" Version)" lt "$(dpkg-deb -f "$new" Version)"
# Refuse to replace a pre-existing install, including a removed package with leftover config.
if dpkg-query -W rolecall >/dev/null 2>&1; then
    echo "Rolecall already exists in the package database. Use a clean VM." >&2
    exit 1
fi
scratch=$(mktemp -d)
cleanup() {
    if dpkg-query -W rolecall >/dev/null 2>&1; then
        run_apt purge -y rolecall || true
    fi
    rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

mkdir -p "$scratch/data/workspace" "$scratch/data/backups" "$scratch/data/config/rolecall"
cp -a examples/workspace/. "$scratch/data/workspace/"
cp -a examples/workspace/. "$scratch/data/backups/fictional-backup/"
printf 'workspace = "%s/workspace"\n' "$scratch/data" > "$scratch/data/config/rolecall/config.toml"
# Package operations run with this fictional HOME and config, never the tester's.
run_apt() {
    sudo env HOME="$scratch/data" XDG_CONFIG_HOME="$scratch/data/config" apt-get "$@"
}
fingerprint() {
    tar --sort=name -cf - -C "$scratch" data | sha256sum
}
before=$(fingerprint)
for deb in "$old" "$new"; do
    run_apt install -y "$deb"
    test "$(fingerprint)" = "$before"
    test "$(cat "$kernel")" = 1
    sudo grep -q '^rolecall ' "$profiles"
    test "$(readlink /usr/bin/rolecall)" = /opt/rolecall/rolecall
    grep -qx 'Exec=/opt/rolecall/rolecall-desktop' /usr/share/applications/dev.rolecall.Rolecall.desktop
    /usr/bin/rolecall --version
    node desktop/tests/fuses.mjs /opt/rolecall/rolecall-desktop
done
xvfb-run -a python3 desktop/tests/installed-deb.py "$scratch/launch"

run_apt remove -y rolecall
test "$(fingerprint)" = "$before"
test ! -e /usr/bin/rolecall
test ! -e /etc/apparmor.d/rolecall
test "$(cat "$kernel")" = 1
if sudo grep -q '^rolecall ' "$profiles"; then
    echo "Rolecall's AppArmor profile is still loaded" >&2
    exit 1
fi

# A local .deb with no remaining configuration disappears from APT on removal.
if dpkg-query -W rolecall >/dev/null 2>&1; then
    run_apt purge -y rolecall
fi
test "$(fingerprint)" = "$before"
