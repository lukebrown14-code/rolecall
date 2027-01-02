#!/bin/sh
# Build two previews and the finished version in a fresh native Arch filesystem. Test upgrading
# between the previews, and the update command from a preview to the finished version.
set -eu

fail() { echo "test-arch-packages: $*" >&2; exit 1; }
[ "$(id -u)" = 0 ] || fail "run as root inside the disposable Arch filesystem"
[ "$(pwd -P)" = /work ] || fail "run from /work with the source checkout mounted there"
case "${PREVIEW_NUMBER:-}" in
    '' | *[!0-9]*) fail "PREVIEW_NUMBER must be an integer" ;;
esac

case "$(uname -m)" in
    x86_64) arch=amd64 ;;
    aarch64) arch=arm64 ;;
    *) fail "unsupported architecture $(uname -m)" ;;
esac

command -v pacman >/dev/null 2>&1 || fail "pacman is required"
command -v makepkg >/dev/null 2>&1 || fail "base-devel must be installed"
pacman -S --needed --noconfirm go nodejs npm python xorg-server-xvfb xorg-xauth curl openssl sudo wget \
    alsa-lib libcups gtk3 libxcomposite libxdamage libxrandr mesa nss xdg-utils
npm ci --prefix desktop --ignore-scripts --no-fund --no-audit

build_root=$(mktemp -d /work/.rolecall-arch-build.XXXXXX)
build_user=rolecall-build
useradd --user-group --create-home "$build_user"
chown "$build_user:$build_user" "$build_root"

pkgbuild_source=packaging/arch/PKGBUILD
old_version="1.0.0preview.${PREVIEW_NUMBER}.0"
new_version="1.0.0preview.${PREVIEW_NUMBER}.1"
release_version=1.0.0
old_build="$build_root/old"
new_build="$build_root/new"
release_build="$build_root/release"
mkdir -p "$old_build" "$new_build" "$release_build"
sed "s/^pkgver=1.0.0$/pkgver=$old_version/" "$pkgbuild_source" > "$old_build/PKGBUILD"
sed "s/^pkgver=1.0.0$/pkgver=$new_version/" "$pkgbuild_source" > "$new_build/PKGBUILD"
sed "s/^pkgver=1.0.0$/pkgver=$release_version/" "$pkgbuild_source" > "$release_build/PKGBUILD"
chown -R "$build_user:$build_user" "$old_build" "$new_build" "$release_build"

build_package() {
    directory=$1
    (
        cd "$directory"
        runuser -u "$build_user" -- env \
            HOME="/home/$build_user" \
            ROLECALL_SOURCE_DIR=/work PKGEXT=.pkg.tar.zst \
            makepkg --force --noconfirm >&2
    )
    package="$directory/rolecall-$2-1-$(uname -m).pkg.tar.zst"
    [ -f "$package" ] || fail "makepkg did not create $package"
    printf '%s\n' "$package"
}

old_package=$(build_package "$old_build" "$old_version")
new_package=$(build_package "$new_build" "$new_version")
release_package=$(build_package "$release_build" "$release_version")
test "$(vercmp "$old_version-1" "$new_version-1")" -lt 0 || fail "preview versions are not ascending"
test "$(vercmp "$new_version-1" "$release_version-1")" -lt 0 || fail "a preview is not older than its finished version"

desktop/tests/installed-arch.sh "$old_package" "$new_package"
python3 desktop/tests/update-command.py "$old_package" "$release_package"
tester_dir=/work/tester
[ ! -e "$tester_dir" ] || fail "$tester_dir already exists; refusing to overwrite it"
mkdir "$tester_dir"
cp "$new_package" "$tester_dir/rolecall_linux_$arch.pkg.tar.zst"
(
    cd "$tester_dir"
    sha256sum "rolecall_linux_$arch.pkg.tar.zst" > checksums.txt
    printf '%s\n' \
        'Rolecall preview package for testers.' \
        'Use fictional data or a copy of your Workspace.' > README.txt
)
echo "Created $tester_dir/rolecall_linux_$arch.pkg.tar.zst"
