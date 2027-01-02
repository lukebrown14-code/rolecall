#!/bin/sh
# Run on a disposable Ubuntu VM with sudo, Xvfb, Node.js and Go. Use --package-only on Debian
# or Ubuntu containers to check package operations without launching the app.
# OLD is a version or preview before 1.0.0, which the update test installs over it.
set -eu

launch=1
if [ "${1:-}" = --package-only ]; then
    launch=0
    shift
fi
[ "$#" -eq 2 ] || { echo "usage: $0 [--package-only] OLD.deb NEW.deb" >&2; exit 2; }
old=$(realpath "$1")
new=$(realpath "$2")
cd "$(dirname "$0")/../.."
kernel=/proc/sys/kernel/apparmor_restrict_unprivileged_userns
profiles=/sys/kernel/security/apparmor/profiles
if [ "$launch" -eq 1 ]; then
    test "$(cat "$kernel")" = 1
    test "$(id -u)" != 0
fi
for deb in "$old" "$new"; do
    test "$(dpkg-deb -f "$deb" Package)" = rolecall
    dpkg-deb -f "$deb" Depends | tr "," "\n" | grep -Eq "^[[:space:]]*xdg-utils$"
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
        as_root dpkg --purge rolecall || true
    fi
    rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

owner="$scratch/data"
mkdir -p "$owner/.rolecall/backups" "$owner/.config/rolecall" \
    "$owner/.local/share/rolecall" "$owner/.local/bin"
cp -a fixtures/old-releases/v0.10.1 "$owner/.rolecall/workspace"
cp -a "$owner/.rolecall/workspace" "$owner/.rolecall/backups/fictional-backup"
printf 'workspace = "%s/.rolecall/workspace"\ntheme = "dark"\n' "$owner" > "$owner/.config/rolecall/config.toml"
printf '#!/bin/sh\necho "old fictional Rolecall"\n' > "$owner/.local/share/rolecall/rolecall"
chmod 755 "$owner/.local/share/rolecall/rolecall"
ln -s ../share/rolecall/rolecall "$owner/.local/bin/rolecall"
cp -a "$owner" "$scratch/before"

as_root() {
    if [ "$(id -u)" != 0 ]; then
        sudo env HOME="$owner" XDG_CONFIG_HOME="$owner/.config" "$@"
    else
        env HOME="$owner" XDG_CONFIG_HOME="$owner/.config" "$@"
    fi
}
unchanged() {
    diff -r --no-dereference "$scratch/before" "$owner"
    echo "$1 preserved the Workspace, backup, settings and old home-folder install."
}

install_and_check() {
    # Some minimal images tell dpkg to omit docs, so check the notices in the archive.
    dpkg-deb --contents "$1" > "$scratch/package-files"
    grep -q ' \./usr/share/doc/rolecall/LICENSE$' "$scratch/package-files"
    grep -q ' \./usr/share/doc/rolecall/LICENSES.chromium.html$' "$scratch/package-files"
    as_root apt-get install -y "$1"
    test -x /usr/bin/xdg-open
    unchanged "$2"
    installed=$(dpkg-query -W -f='${Version}' rolecall)
    test "$installed" = "$(dpkg-deb -f "$1" Version)"
    test "$(PATH=/usr/bin:/bin command -v rolecall)" = /usr/bin/rolecall
    test "$(readlink -f /usr/bin/rolecall)" = /opt/rolecall/rolecall
    test "$(/usr/bin/rolecall --version)" = "rolecall v$(printf '%s' "$installed" | tr '~' '-')"
    launcher=/usr/share/applications/dev.rolecall.Rolecall.desktop
    grep -qx 'Exec=/opt/rolecall/rolecall-desktop' "$launcher"
    # Electron derives the X11 window class from desktopName without .desktop.
    grep -xqF 'StartupWMClass=dev.rolecall.Rolecall' "$launcher"
    grep -qF '"desktopName":"dev.rolecall.Rolecall.desktop"' /opt/rolecall/resources/app/package.json
    test -f /usr/share/icons/hicolor/scalable/apps/dev.rolecall.Rolecall.svg
    test -f /usr/share/doc/rolecall/copyright
    test -d /opt/rolecall/plugin
    cmp scripts/tests/testdata/old-install/released-files.txt /opt/rolecall/old-install-files.txt
    test -z "$(find /opt/rolecall \( -name tests -o -name '*.test.js' -o -name node_modules -o -perm /6000 \) -print)"
    test ! -e /opt/rolecall/chrome-sandbox
    test ! -e /opt/rolecall/resources/default_app.asar
    ldd /opt/rolecall/rolecall-desktop > "$scratch/ldd"
    if grep 'not found' "$scratch/ldd"; then
        return 1
    fi
    if [ "$launch" -eq 1 ]; then
        test "$(cat "$kernel")" = 1
        as_root grep -q '^rolecall ' "$profiles"
        node desktop/tests/fuses.mjs /opt/rolecall/rolecall-desktop
        echo "All nine fuses in the installed Electron executable are disabled."
    fi
}

check_removed() {
    test ! -e /usr/bin/rolecall
    test ! -e /opt/rolecall/rolecall-desktop
    test ! -e /usr/share/applications/dev.rolecall.Rolecall.desktop
    test ! -e /etc/apparmor.d/rolecall
    if [ "$launch" -eq 1 ]; then
        test "$(cat "$kernel")" = 1
        as_root awk '$1 == "rolecall" {found=1} END {exit found}' "$profiles"
    fi
}

install_and_check "$old" Install
install_and_check "$new" Upgrade
if [ "$launch" -eq 1 ]; then
    mkdir -p "$scratch/desktop/tests"
    cp /opt/rolecall/resources/app/menu.js "$scratch/desktop/"
    cp desktop/tests/menu.test.js "$scratch/desktop/tests/"
    node --test "$scratch/desktop/tests/menu.test.js"
    xvfb-run -a python3 desktop/tests/installed-deb.py "$scratch/launch"
fi

as_root apt-get remove -y rolecall
check_removed
unchanged Removal
# A local package with no conffiles can disappear from apt's index after removal.
as_root dpkg --purge rolecall
unchanged Purge

install_and_check "$new" Reinstall
as_root apt-get purge -y rolecall
check_removed
unchanged 'Direct purge'

if [ "$launch" -eq 1 ]; then
    # Rolecall offers finished versions only, and the packages under test are previews.
    scripts/package-deb.sh 1.0.0 "$(dpkg --print-architecture)" "$scratch/release"
    sudo python3 desktop/tests/update-command.py "$old" "$scratch/release/$(basename "$old")"
fi
