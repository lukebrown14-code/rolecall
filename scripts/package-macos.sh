#!/bin/sh
# Build and package the macOS release artifacts for Rolecall (run on a macOS runner):
#   - rolecall_macos_universal.dmg         (Universal Rolecall.app: arm64 + amd64, icon, Info.plist, Plugin)
#   - rolecall_nogui_darwin_<arch>.tar.gz  (pure-Go MCP-only build + Plugin, for arm64 and amd64)
#
# Usage:
#   scripts/package-macos.sh [--version VERSION] [--out DIR] [--variant all|app|nogui]
#
# Environment:
#   CODESIGN_IDENTITY  Developer ID Application identity to sign with (default "-", ad-hoc)
#
# Needs only tools that ship with macOS and the Xcode Command Line Tools: go, clang, lipo,
# codesign, hdiutil, iconutil, sips and qlmanage (rsvg-convert is used instead of qlmanage
# when installed). The app icon is rendered from packaging/linux/dev.rolecall.Rolecall.svg.
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
version="${VERSION:-dev}"
out_dir="${OUT_DIR:-dist}"
variant="all"
identity="${CODESIGN_IDENTITY:--}"

# Keep in step with LSMinimumSystemVersion below; window_darwin.m guards newer APIs.
min_macos="12.0"
bundle_id="dev.rolecall.Rolecall"
icon_svg="$repo_root/packaging/linux/dev.rolecall.Rolecall.svg"

fail() {
  echo "package-macos: $*" >&2
  exit 1
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      [ "$#" -ge 2 ] || fail "--version requires a value"
      version="$2"
      shift 2
      ;;
    --out)
      [ "$#" -ge 2 ] || fail "--out requires a value"
      out_dir="$2"
      shift 2
      ;;
    --variant)
      [ "$#" -ge 2 ] || fail "--variant requires a value"
      variant="$2"
      shift 2
      ;;
    -h | --help)
      sed -n '2,14p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      fail "unknown argument: $1"
      ;;
  esac
done

[ "$(uname -s)" = "Darwin" ] || fail "must run on macOS (got $(uname -s))"

case "$variant" in
  all | app | nogui) ;;
  *) fail "unsupported variant '$variant' (expected all, app, or nogui)" ;;
esac

mkdir -p "$out_dir"
out_abs=$(CDPATH= cd -- "$out_dir" && pwd)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT INT TERM

cd "$repo_root"

# Info.plist wants a numeric version; drop any prerelease suffix (1.2.3-rc.1 -> 1.2.3).
# A non-numeric version such as "dev" falls back to 0.0.0.
plist_version=$(printf '%s' "$version" | sed 's/^v//; s/[-+].*//')
case "$plist_version" in
  [0-9]*) ;;
  *) plist_version="0.0.0" ;;
esac

build_arch() {
  arch="$1"
  out="$2"
  echo "Building macOS GUI binary (version=$version, arch=$arch)..."
  MACOSX_DEPLOYMENT_TARGET="$min_macos" CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${version}" \
    -o "$out" \
    ./cmd/rolecall
}

# Render the SVG to a 1024px PNG: rsvg-convert when present, otherwise Quick Look
# (qlmanage), which renders SVG on every macOS release. sips then scales it down.
render_icon_png() {
  png="$1"
  if command -v rsvg-convert >/dev/null 2>&1; then
    rsvg-convert -w 1024 -h 1024 "$icon_svg" -o "$png"
    return
  fi
  ql_dir="$work/ql"
  mkdir -p "$ql_dir"
  qlmanage -t -s 1024 -o "$ql_dir" "$icon_svg" >/dev/null 2>&1 || true
  [ -f "$ql_dir/$(basename -- "$icon_svg").png" ] || fail "could not render $icon_svg (qlmanage failed)"
  mv "$ql_dir/$(basename -- "$icon_svg").png" "$png"
}

make_icns() {
  icns="$1"
  base="$work/icon-1024.png"
  iconset="$work/AppIcon.iconset"
  render_icon_png "$base"
  mkdir -p "$iconset"
  for size in 16 32 128 256 512; do
    double=$((size * 2))
    sips -z "$size" "$size" "$base" --out "$iconset/icon_${size}x${size}.png" >/dev/null
    sips -z "$double" "$double" "$base" --out "$iconset/icon_${size}x${size}@2x.png" >/dev/null
  done
  iconutil -c icns "$iconset" -o "$icns"
}

write_info_plist() {
  cat > "$1" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key>
  <string>en</string>
  <key>CFBundleExecutable</key>
  <string>rolecall</string>
  <key>CFBundleIconFile</key>
  <string>AppIcon</string>
  <key>CFBundleIdentifier</key>
  <string>${bundle_id}</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>Rolecall</string>
  <key>CFBundleDisplayName</key>
  <string>Rolecall</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>${plist_version}</string>
  <key>CFBundleVersion</key>
  <string>${plist_version}</string>
  <key>LSApplicationCategoryType</key>
  <string>public.app-category.productivity</string>
  <key>LSMinimumSystemVersion</key>
  <string>${min_macos}</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSPrincipalClass</key>
  <string>NSApplication</string>
  <!-- The window loads the local server at http://127.0.0.1; this allows only loopback and
       local-network plain HTTP, not arbitrary insecure loads. -->
  <key>NSAppTransportSecurity</key>
  <dict>
    <key>NSAllowsLocalNetworking</key>
    <true/>
  </dict>
</dict>
</plist>
PLIST
}

sign_path() {
  if [ "$identity" = "-" ]; then
    codesign --sign - --force --deep "$1"
  else
    codesign --sign "$identity" --force --deep --options runtime --timestamp "$1"
  fi
}

build_app() {
  build_arch arm64 "$work/rolecall-arm64"
  build_arch amd64 "$work/rolecall-amd64"

  app="$work/dmg/Rolecall.app"
  contents="$app/Contents"
  mkdir -p "$contents/MacOS" "$contents/Resources"

  lipo -create -output "$contents/MacOS/rolecall" "$work/rolecall-arm64" "$work/rolecall-amd64"
  chmod 755 "$contents/MacOS/rolecall"
  archs=$(lipo -archs "$contents/MacOS/rolecall")
  # Check each architecture on its own: lipo lists them in either order, separated by one
  # space, so a single pattern needing a space on both sides of each name never matches.
  case " $archs " in *" arm64 "*) ;; *) fail "binary is not Universal (lipo reports: $archs)" ;; esac
  case " $archs " in *" x86_64 "*) ;; *) fail "binary is not Universal (lipo reports: $archs)" ;; esac

  write_info_plist "$contents/Info.plist"
  make_icns "$contents/Resources/AppIcon.icns"
  "$repo_root/scripts/stage-plugin.sh" "$contents/Resources"

  if [ "$identity" = "-" ]; then
    echo "Ad-hoc signing Rolecall.app..."
  else
    echo "Signing Rolecall.app with Developer ID identity..."
  fi
  sign_path "$app"
  codesign --verify --deep --strict "$app"

  # Drag-to-Applications layout inside the disk image.
  ln -s /Applications "$work/dmg/Applications"

  dmg="$out_abs/rolecall_macos_universal.dmg"
  rm -f "$dmg"
  hdiutil create -quiet -volname "Rolecall" -srcfolder "$work/dmg" -fs HFS+ -format UDZO -ov "$dmg"
  if [ "$identity" != "-" ]; then
    codesign --sign "$identity" --timestamp "$dmg"
  fi
  echo "Wrote $dmg"
}

build_nogui() {
  arch="$1"
  stage="$work/nogui-$arch"
  mkdir -p "$stage"

  echo "Building macOS nogui (MCP-only) binary (version=$version, arch=$arch)..."
  CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build \
    -trimpath \
    -tags nogui \
    -ldflags "-s -w -X main.version=${version}" \
    -o "$stage/rolecall" \
    ./cmd/rolecall
  chmod 755 "$stage/rolecall"

  "$repo_root/scripts/stage-plugin.sh" "$stage"
  cp -p "$repo_root/LICENSE" "$stage/LICENSE"
  cp -p "$repo_root/README.md" "$stage/README.md"

  archive="$out_abs/rolecall_nogui_darwin_${arch}.tar.gz"
  GZIP=-n tar -czf "$archive" -C "$stage" rolecall plugin LICENSE README.md
  echo "Wrote $archive"
}

if [ "$variant" = "all" ] || [ "$variant" = "app" ]; then
  build_app
fi
if [ "$variant" = "all" ] || [ "$variant" = "nogui" ]; then
  build_nogui arm64
  build_nogui amd64
fi
