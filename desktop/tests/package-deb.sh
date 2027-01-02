#!/bin/sh
# Build a test-only Debian package. Run from the repository root.
set -eu
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM
out=${1:?Usage: desktop/tests/package-deb.sh OUTPUT.deb}
version=0.0.506
package=rolecall-506
root="$scratch/package"
install="$root/opt/$package"
mkdir -p "$scratch/npm" "$install" "$root/DEBIAN" "$root/etc/apparmor.d"
cp desktop/package.json desktop/package-lock.json "$scratch/npm/"
npm ci --prefix "$scratch/npm" --cache "$scratch/npm-cache"
electron="$scratch/npm/node_modules/electron"
electron_config_cache="$scratch/electron-cache" node "$electron/install.js"
cp -R "$electron/dist/." "$install/"
mv "$install/electron" "$install/rolecall-electron"
# Use Chromium's namespace sandbox. This package grants no setuid privileges.
rm "$install/chrome-sandbox"

app="$install/resources/app"
mkdir -p "$app/tests"
cp desktop/main.js desktop/menu.js "$app/"
cp desktop/tests/smoke.js desktop/tests/page.js "$app/tests/"
printf '{"name":"rolecall-desktop","version":"%s","main":"tests/smoke.js"}\n' "$version" > "$app/package.json"
CGO_ENABLED=0 go build -tags nogui -ldflags "-X main.version=v$version" -o "$install/rolecall" ./cmd/rolecall

cat > "$root/DEBIAN/control" <<CONTROL
Package: $package
Version: $version
Architecture: $(dpkg --print-architecture)
Maintainer: Rolecall project
Depends: apparmor, libgtk-3-0t64, libnss3, libasound2t64, libgbm1
Description: Rolecall Electron sandbox test package
CONTROL
cat > "$root/etc/apparmor.d/$package" <<'PROFILE'
abi <abi/4.0>,
include <tunables/global>

profile rolecall-506 /opt/rolecall-506/rolecall-electron flags=(unconfined) {
  userns,
}
PROFILE
cat > "$root/DEBIAN/postinst" <<'POSTINST'
#!/bin/sh
set -eu
if [ "$1" = configure ]; then
    apparmor_parser -r /etc/apparmor.d/rolecall-506
fi
POSTINST
cat > "$root/DEBIAN/prerm" <<'PRERM'
#!/bin/sh
set -eu
if [ "$1" = remove ]; then
    apparmor_parser -R /etc/apparmor.d/rolecall-506
fi
PRERM
chmod 755 "$root/DEBIAN/postinst" "$root/DEBIAN/prerm"
dpkg-deb --root-owner-group --build "$root" "$out"
