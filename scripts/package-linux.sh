#!/bin/sh
# Build and package native Linux release tarballs for Rolecall:
#   - rolecall_linux_<arch>.tar.gz        (GTK4 + WebKitGTK 6.0 native Desktop app + MCP + Plugin + desktop entry + icon)
#   - rolecall_nogui_linux_<arch>.tar.gz  (pure-Go MCP-only build with no GUI libraries + Plugin)
#
# Usage:
#   scripts/package-linux.sh [--version VERSION] [--arch amd64|arm64] [--out DIR] [--variant all|gui|nogui]
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
version="${VERSION:-dev}"
arch="${ARCH:-}"
out_dir="${OUT_DIR:-dist}"
variant="all"

fail() {
  echo "package-linux: $*" >&2
  exit 1
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      [ "$#" -ge 2 ] || fail "--version requires a value"
      version="$2"
      shift 2
      ;;
    --arch)
      [ "$#" -ge 2 ] || fail "--arch requires a value"
      arch="$2"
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
      sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      fail "unknown argument: $1"
      ;;
  esac
done

[ "$(uname -s)" = "Linux" ] || fail "must run on Linux (got $(uname -s))"

case "$(uname -m)" in
  x86_64 | amd64) host_arch="amd64" ;;
  aarch64 | arm64) host_arch="arm64" ;;
  *) fail "unsupported host architecture $(uname -m)" ;;
esac

if [ -z "$arch" ]; then
  arch="$host_arch"
fi

case "$arch" in
  amd64 | arm64) ;;
  *) fail "unsupported target architecture '$arch' (expected amd64 or arm64)" ;;
esac

case "$variant" in
  all | gui | nogui) ;;
  *) fail "unsupported variant '$variant' (expected all, gui, or nogui)" ;;
esac

mkdir -p "$out_dir"
out_abs=$(CDPATH= cd -- "$out_dir" && pwd)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT INT TERM

cd "$repo_root"

build_gui() {
  [ "$arch" = "$host_arch" ] ||
    fail "GUI build must run natively on $arch (host is $host_arch)"

  stage="$work/gui"
  mkdir -p "$stage"

  echo "Building Linux GUI binary (version=$version, arch=$arch)..."
  CGO_ENABLED=1 go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${version}" \
    -o "$stage/rolecall" \
    ./cmd/rolecall
  chmod 755 "$stage/rolecall"

  "$repo_root/scripts/stage-plugin.sh" "$stage"
  cp -p "$repo_root/packaging/linux/dev.rolecall.Rolecall.desktop" "$stage/dev.rolecall.Rolecall.desktop"
  cp -p "$repo_root/packaging/linux/dev.rolecall.Rolecall.svg" "$stage/dev.rolecall.Rolecall.svg"
  cp -p "$repo_root/LICENSE" "$stage/LICENSE"
  cp -p "$repo_root/README.md" "$stage/README.md"

  archive="$out_abs/rolecall_linux_${arch}.tar.gz"
  GZIP=-n tar -czf "$archive" -C "$stage" \
    rolecall \
    plugin \
    dev.rolecall.Rolecall.desktop \
    dev.rolecall.Rolecall.svg \
    LICENSE \
    README.md
  echo "Wrote $archive"
}

verify_no_gui_links() {
  bin="$1"
  if command -v ldd >/dev/null 2>&1; then
    libs=$(ldd "$bin" 2>&1 || true)
    if printf '%s\n' "$libs" | grep -iqE 'gtk|webkit'; then
      fail "unexpected GTK/WebKit dynamic dependency in nogui binary:\n$libs"
    fi
  fi
  if command -v readelf >/dev/null 2>&1; then
    if readelf -d "$bin" 2>/dev/null | grep -iqE 'gtk|webkit'; then
      fail "unexpected GTK/WebKit NEEDED entry in nogui binary"
    fi
  fi
}

build_nogui() {
  stage="$work/nogui"
  mkdir -p "$stage"

  echo "Building Linux nogui (MCP-only) binary (version=$version, arch=$arch)..."
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build \
    -trimpath \
    -tags nogui \
    -ldflags "-s -w -X main.version=${version}" \
    -o "$stage/rolecall" \
    ./cmd/rolecall
  chmod 755 "$stage/rolecall"

  verify_no_gui_links "$stage/rolecall"

  "$repo_root/scripts/stage-plugin.sh" "$stage"
  cp -p "$repo_root/LICENSE" "$stage/LICENSE"
  cp -p "$repo_root/README.md" "$stage/README.md"
  # What Rolecall released up to now, so that install.sh can tell an old program's files from yours.
  cp "$repo_root/scripts/tests/testdata/old-install/released-files.txt" "$stage/old-install-files.txt"

  archive="$out_abs/rolecall_nogui_linux_${arch}.tar.gz"
  GZIP=-n tar -czf "$archive" -C "$stage" \
    rolecall \
    plugin \
    LICENSE \
    README.md \
    old-install-files.txt
  echo "Wrote $archive"
}

if [ "$variant" = "all" ] || [ "$variant" = "gui" ]; then
  build_gui
fi
if [ "$variant" = "all" ] || [ "$variant" = "nogui" ]; then
  build_nogui
fi
