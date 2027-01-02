#!/bin/sh
# Usage: scripts/package-deb.sh VERSION amd64|arm64 OUT_DIR
set -eu
umask 022

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
fail() { echo "package-deb: $*" >&2; exit 1; }
[ "$#" -eq 3 ] || fail "expected VERSION amd64|arm64 OUT_DIR"
version=${1#v}
arch=$2
out=$3
case "$arch" in
    amd64) electron_arch=x64 ;;
    arm64) electron_arch=arm64 ;;
    *) fail "unsupported architecture '$arch'" ;;
esac
printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9]+([.-][a-zA-Z0-9]+)*)?$' ||
    fail "expected a release version, such as 1.0.0 or 1.0.0-preview.1"
# Debian sorts a tilde before the final release.
deb_version=$(printf '%s' "$version" | sed 's/-/~/')

mkdir -p "$out"
out=$(CDPATH= cd -- "$out" && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM
cd "$repo_root"

root="$scratch/package"
install="$root/opt/rolecall"
assets=packaging/linux
docs="$root/usr/share/doc/rolecall"
app="$install/resources/app"
mkdir -p "$install" "$root/DEBIAN" "$root/etc/apparmor.d" "$docs" \
    "$root/usr/bin" "$root/usr/share/applications" "$root/usr/share/icons/hicolor/scalable/apps"

# Keep the target Electron separate from the host's desktop development install.
mkdir -p "$scratch/npm/tests"
cp desktop/package.json desktop/package-lock.json desktop/fuses.mjs "$scratch/npm/"
cp desktop/tests/fuses.mjs "$scratch/npm/tests/"
npm ci --ignore-scripts --prefix "$scratch/npm" --no-audit --no-fund
electron="$scratch/npm/node_modules/electron"
ELECTRON_INSTALL_PLATFORM=linux ELECTRON_INSTALL_ARCH="$electron_arch" node "$electron/install.js"
cp -R "$electron/dist/." "$install/"
mv "$install/electron" "$install/rolecall-desktop"
rm "$install/chrome-sandbox" "$install/resources/default_app.asar"
node "$scratch/npm/fuses.mjs" "$install/rolecall-desktop"
node "$scratch/npm/tests/fuses.mjs" "$install/rolecall-desktop"

mkdir -p "$app"
cp desktop/main.js desktop/menu.js "$app/"
node -e 'const fs = require("node:fs"); const [src, dest, version, desktopName] = process.argv.slice(1);
const { name, main } = JSON.parse(fs.readFileSync(src));
fs.writeFileSync(dest, JSON.stringify({ name, main, version, desktopName }) + "\n");' \
    desktop/package.json "$app/package.json" "$version" dev.rolecall.Rolecall.desktop
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -tags nogui \
    -ldflags "-s -w -X main.version=v$version" -o "$install/rolecall" ./cmd/rolecall
scripts/stage-plugin.sh "$install"
# What Rolecall released up to now, so that install.sh can tell an old program's files from yours.
install -m 644 scripts/tests/testdata/old-install/released-files.txt "$install/old-install-files.txt"
cp LICENSE "$docs/copyright"
mv "$install/LICENSE" "$install/LICENSES.chromium.html" "$docs/"
ln -s /opt/rolecall/rolecall "$root/usr/bin/rolecall"
sed 's|^Exec=.*|Exec=/opt/rolecall/rolecall-desktop|' "$assets/dev.rolecall.Rolecall.desktop" \
    > "$root/usr/share/applications/dev.rolecall.Rolecall.desktop"
cp "$assets/dev.rolecall.Rolecall.svg" "$root/usr/share/icons/hicolor/scalable/apps/"
install -m 644 "$assets/deb/rolecall" "$root/etc/apparmor.d/rolecall"
install -m 755 "$assets/deb/postinst" "$assets/deb/prerm" "$root/DEBIAN/"

cat > "$root/DEBIAN/control" <<CONTROL
Package: rolecall
Version: $deb_version
Architecture: $arch
Section: office
Priority: optional
Maintainer: Rolecall project
Depends: apparmor, libgtk-3-0t64, libnss3, libasound2t64, libgbm1, libcups2t64, libxcomposite1, libxdamage1, libxrandr2, xdg-utils
Description: Local job application tracker
 Track job applications, deadlines, and follow-ups on your own computer.
CONTROL
dpkg-deb --root-owner-group --build "$root" "$scratch/rolecall.deb"
mv "$scratch/rolecall.deb" "$out/rolecall_linux_$arch.deb"
