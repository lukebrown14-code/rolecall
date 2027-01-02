#!/bin/sh
# Run as root inside a disposable Arch Linux x86_64 or aarch64 VM/container.
# Packages must match the running architecture and be in ascending version order.
set -eu
[ "$(id -u)" = 0 ] || { echo "run this package lifecycle test as root in a disposable Arch environment" >&2; exit 1; }
[ "$#" -eq 2 ] || { echo "usage: $0 OLD.pkg.tar.zst NEW.pkg.tar.zst" >&2; exit 2; }
old=$(realpath "$1")
new=$(realpath "$2")
cd "$(dirname "$0")/../.."

package_info() { bsdtar -xOf "$1" .PKGINFO; }
package_name() { package_info "$1" | sed -n 's/^pkgname = //p'; }
# What the app calls a package's version: 1.0.0-preview.1 for pacman's 1.0.0preview.1-1.
app_version() { package_version "$1" | sed -E 's/-[^-]*$//; s/^([0-9.]+)([a-z])/\1-\2/'; }
package_version() { package_info "$1" | sed -n 's/^pkgver = //p'; }
for package in "$old" "$new"; do
    test "$(package_name "$package")" = rolecall
    test "$(package_info "$package" | sed -n 's/^arch = //p')" = "$(uname -m)"
    dependencies=$(package_info "$package" | sed -n 's/^depend = //p')
    for required in alsa-lib libcups gtk3 libxcomposite libxdamage libxrandr mesa nss xdg-utils; do
        if ! printf '%s\n' "$dependencies" | grep -Fxq "$required"; then
            echo "Missing Arch runtime dependency: $required" >&2
            exit 1
        fi
    done
    if printf '%s\n' "$dependencies" | grep -Eiq '^(cups$|gtk4|webkitgtk)'; then
        echo "the Arch desktop package must not require the CUPS server, GTK4 or WebKitGTK" >&2
        exit 1
    fi
done
test "$(vercmp "$(package_version "$old")" "$(package_version "$new")")" -lt 0
if pacman -Q rolecall >/dev/null 2>&1; then
    echo "Rolecall is already installed. Use a clean Arch environment." >&2
    exit 1
fi

scratch=$(mktemp -d)
smoke_home=$(mktemp -d)
cleanup() {
    env HOME="$owner" XDG_CONFIG_HOME="$owner/.config" \
        pacman -R --noconfirm rolecall >/dev/null 2>&1 || true
    rm -rf "$smoke_home"
    rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

owner="$scratch/data"
mkdir -p "$owner/.rolecall/backups" "$owner/.config/rolecall" \
    "$owner/.local/share/rolecall" "$owner/.local/bin"
cp -a fixtures/old-releases/v0.10.1 "$owner/.rolecall/workspace"
cp -a "$owner/.rolecall/workspace" "$owner/.rolecall/backups/fictional-backup"
printf 'workspace = "%s/.rolecall/workspace"\ntheme = "dark"\n' "$owner" \
    > "$owner/.config/rolecall/config.toml"
printf '#!/bin/sh\necho "old fictional Rolecall"\n' > "$owner/.local/share/rolecall/rolecall"
chmod 755 "$owner/.local/share/rolecall/rolecall"
ln -s ../share/rolecall/rolecall "$owner/.local/bin/rolecall"
cp -a "$owner" "$scratch/before"

unchanged() {
    diff -r --no-dereference "$scratch/before" "$owner"
    echo "$1 preserved the Workspace, backup, settings and old home-folder install."
}
as_owner() {
    env HOME="$owner" XDG_CONFIG_HOME="$owner/.config" "$@"
}
installed() {
    test "$(pacman -Q rolecall | awk '{print $2}')" = "$(package_version "$1")"
    test "$(readlink -f /usr/bin/rolecall)" = /usr/lib/rolecall/rolecall
    test "$(/usr/bin/rolecall --version)" = "rolecall v$(app_version "$1")"
    test "$(/usr/bin/rolecall --version)" = "rolecall v$(node -p "require('/usr/lib/rolecall/resources/app/package.json').version")"
    test -x /usr/lib/rolecall/rolecall-desktop
    node desktop/tests/fuses.mjs /usr/lib/rolecall/rolecall-desktop
    test -f /usr/lib/rolecall/resources/app/main.js
    test -d /usr/lib/rolecall/plugin
    cmp scripts/tests/testdata/old-install/released-files.txt /usr/lib/rolecall/old-install-files.txt
    test -f /usr/share/licenses/rolecall/LICENSE
    test -f /usr/share/licenses/rolecall/LICENSES.chromium.html
    test -f /usr/share/applications/dev.rolecall.Rolecall.desktop
    grep -qx 'Exec=/usr/lib/rolecall/rolecall-desktop' \
        /usr/share/applications/dev.rolecall.Rolecall.desktop
    test -z "$(find /usr/lib/rolecall \( -name tests -o -name '*.test.js' -o -name node_modules -o -perm /6000 \) -print)"
    test ! -e /usr/lib/rolecall/chrome-sandbox
    test ! -e /usr/lib/rolecall/resources/default_app.asar
    unchanged "Installing $(package_version "$1")"
}
removed() {
    test ! -e /usr/bin/rolecall
    test ! -e /usr/lib/rolecall/rolecall-desktop
    test ! -e /usr/share/applications/dev.rolecall.Rolecall.desktop
}

as_owner pacman -U --noconfirm "$old"
installed "$old"
as_owner pacman -U --noconfirm "$new"
installed "$new"
chown nobody:nobody "$smoke_home"
xvfb-run -a sh -c '
    chmod 755 "$(dirname "$XAUTHORITY")"
    chmod 644 "$XAUTHORITY"
    exec python3 "$1" "$2" --arch "$3"
' sh desktop/tests/installed-deb.py "$smoke_home" /usr/lib/rolecall/rolecall-desktop
as_owner pacman -R --noconfirm rolecall
removed
unchanged Removal
as_owner pacman -U --noconfirm "$new"
installed "$new"
as_owner pacman -R --noconfirm rolecall
removed
unchanged 'Direct removal'
