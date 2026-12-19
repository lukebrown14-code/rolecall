#!/bin/sh
# Install rolecall and its bundled Plugin from a GitHub release; no Go required.
#
#   curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
#
# Environment:
#   ROLECALL_VERSION  release tag to install, such as v0.8.0 (default: latest)
#   ROLECALL_PREFIX   install prefix (default: ~/.local)
#   ROLECALL_VARIANT  release variant: desktop (default) or nogui (MCP-only, no GUI libraries)
#   ROLECALL_BASE_URL release download URL to use instead of GitHub (mirrors and tests)
#
# macOS desktop installs Rolecall.app from the Universal .dmg instead (see below), and:
#   ROLECALL_APP_DIR  where to put Rolecall.app (default: /Applications if writable, else ~/Applications)
#
# Layout: $PREFIX/share/rolecall holds the executable and plugin/ side by side, and
# $PREFIX/bin/rolecall links to it, so rolecall finds the Plugin without configuration.
# On Linux, desktop builds also install the .desktop launcher entry under
# $PREFIX/share/applications/ and the SVG icon under $PREFIX/share/icons/hicolor/scalable/apps/.
# On macOS, the desktop variant copies Rolecall.app into the app directory and links
# $PREFIX/bin/rolecall to Rolecall.app/Contents/MacOS/rolecall, which finds the Plugin in
# Contents/Resources/plugin. The nogui variant uses the tarball layout on every OS.
set -eu

repo="lukebrown14-code/rolecall"
app_id="dev.rolecall.Rolecall"

fail() { echo "rolecall install: $*" >&2; exit 1; }

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    fail "curl or wget is required"
  fi
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d' ' -f1
  else
    fail "sha256sum or shasum is required to verify the download"
  fi
}

install_linux_desktop_assets() {
  prefix="$1"
  home_dir="$2"
  exec_path="$3"

  desktop_src="$home_dir/${app_id}.desktop"
  icon_src="$home_dir/${app_id}.svg"
  apps_dir="$prefix/share/applications"
  icons_root="$prefix/share/icons/hicolor"
  icons_dir="$icons_root/scalable/apps"

  if [ -f "$desktop_src" ]; then
    mkdir -p "$apps_dir"
    # Quote Exec per the FreeDesktop Desktop Entry Spec only when the path has spaces or
    # reserved characters, and point directly at $PREFIX/bin/rolecall so Wayland/systemd
    # launchers work even when ~/.local/bin is not in their default PATH.
    case "$exec_path" in
      *[[:space:]\"\'\\\$]*)
        escaped=$(printf '%s' "$exec_path" | sed 's/["\\$`]/\\&/g')
        exec_value="\"$escaped\""
        ;;
      *)
        exec_value="$exec_path"
        ;;
    esac
    awk -v val="$exec_value" '/^Exec=/ { print "Exec=" val; next } { print }' \
      "$desktop_src" > "$apps_dir/${app_id}.desktop"
    chmod 644 "$apps_dir/${app_id}.desktop"
    if command -v update-desktop-database >/dev/null 2>&1; then
      update-desktop-database "$apps_dir" >/dev/null 2>&1 || true
    fi
  fi

  if [ -f "$icon_src" ]; then
    mkdir -p "$icons_dir"
    cp "$icon_src" "$icons_dir/${app_id}.svg"
    chmod 644 "$icons_dir/${app_id}.svg"
    if command -v gtk-update-icon-cache >/dev/null 2>&1; then
      gtk-update-icon-cache -q -t -f "$icons_root" >/dev/null 2>&1 || true
    fi
  fi
}

# Tell the user about PATH and the next commands once an install is done.
# $1 is the absolute bin dir, $2 the one as configured.
finish_install() {
  case ":$PATH:" in
    *":$1:"* | *":$2:"*) ;;
    *) echo "Add $1 to your PATH to run rolecall from anywhere." ;;
  esac

  # An update keeps the Workspace; a first install says the next commands.
  if [ ! -f "$HOME/.config/rolecall/config.toml" ]; then
    echo
    echo "Next:"
    if [ "$variant" = "nogui" ]; then
      echo "  rolecall mcp        # start the MCP server from your AI client"
      echo "  rolecall --browser  # open the desktop app in your browser"
    else
      echo "  rolecall            # opens the desktop app and creates ~/rolecall on first run (also in your application launcher)"
    fi
  fi
}

# Install Rolecall.app from the Universal .dmg and link rolecall onto the PATH.
# Sets app_path (the installed bundle) for the caller's summary.
install_macos_app() {
  dmg="$1"
  bin_dir="$2"
  command -v hdiutil >/dev/null 2>&1 || fail "hdiutil is required to open the .dmg"

  app_dir="${ROLECALL_APP_DIR:-}"
  if [ -z "$app_dir" ]; then
    if [ -d /Applications ] && [ -w /Applications ]; then
      app_dir=/Applications
    else
      app_dir="$HOME/Applications"
    fi
  fi
  app_path="$app_dir/Rolecall.app"

  mount="$tmp/mount"
  mkdir "$mount"
  hdiutil attach -quiet -nobrowse -readonly -mountpoint "$mount" "$dmg" ||
    fail "could not open $dmg"
  # Detach on every exit path after this point; the main trap still removes $tmp.
  trap 'hdiutil detach -quiet "$mount" >/dev/null 2>&1 || true; rm -rf "$tmp"' EXIT INT TERM
  [ -x "$mount/Rolecall.app/Contents/MacOS/rolecall" ] || fail "the .dmg does not contain Rolecall.app"

  # Replace a previous install, but never delete a directory that is not a Rolecall app.
  if [ -e "$app_path" ] && [ ! -x "$app_path/Contents/MacOS/rolecall" ]; then
    fail "$app_path exists and is not a Rolecall app; remove it or set ROLECALL_APP_DIR"
  fi
  mkdir -p "$app_dir" "$bin_dir"
  rm -rf "$app_path"
  cp -R "$mount/Rolecall.app" "$app_path"
  hdiutil detach -quiet "$mount" >/dev/null 2>&1 || true
  # Installed from a download the script verified, so skip the first-launch Gatekeeper prompt.
  if command -v xattr >/dev/null 2>&1; then
    xattr -dr com.apple.quarantine "$app_path" >/dev/null 2>&1 || true
  fi

  app_abs=$(CDPATH= cd -- "$app_path" && pwd)
  app_path="$app_abs"
  bin_abs=$(CDPATH= cd -- "$bin_dir" && pwd)
  ln -sf "$app_path/Contents/MacOS/rolecall" "$bin_abs/rolecall"
}

main() {
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "unsupported OS $(uname -s); see the README for other install options" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "unsupported architecture $(uname -m)" ;;
  esac

  variant="${ROLECALL_VARIANT:-}"
  case "$variant" in
    "" | desktop)
      if [ "$os" = "darwin" ]; then
        archive="rolecall_macos_universal.dmg"
      else
        archive="rolecall_${os}_${arch}.tar.gz"
      fi
      ;;
    nogui)
      archive="rolecall_nogui_${os}_${arch}.tar.gz"
      ;;
    *)
      fail "unsupported ROLECALL_VARIANT '$variant' (expected empty, desktop, or nogui)"
      ;;
  esac

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT INT TERM

  version="${ROLECALL_VERSION:-latest}"
  if [ -n "${ROLECALL_BASE_URL:-}" ]; then
    base="$ROLECALL_BASE_URL"
  else
    if [ "$version" = latest ]; then
      # Resolve the tag through the API: the releases/latest/download redirect can
      # stay cached on the previous release for a while after a new one ships.
      download "https://api.github.com/repos/$repo/releases/latest" "$tmp/latest.json" ||
        fail "could not look up the latest release"
      version=$(sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' "$tmp/latest.json" | head -n 1)
      [ -n "$version" ] || fail "could not read the latest release tag"
    fi
    base="https://github.com/$repo/releases/download/$version"
  fi

  prefix="${ROLECALL_PREFIX:-$HOME/.local}"
  home_dir="$prefix/share/rolecall"
  bin_dir="$prefix/bin"

  echo "Downloading $archive ($version)..."
  download "$base/$archive" "$tmp/$archive" || fail "could not download $base/$archive"
  download "$base/checksums.txt" "$tmp/checksums.txt" || fail "could not download checksums.txt"

  expected=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
  [ -n "$expected" ] || fail "$archive is not listed in checksums.txt"
  [ "$(sha256 "$tmp/$archive")" = "$expected" ] || fail "checksum mismatch for $archive"

  if [ "$os" = "darwin" ] && [ "$archive" = "rolecall_macos_universal.dmg" ]; then
    install_macos_app "$tmp/$archive" "$bin_dir"
    echo "Installed Rolecall.app to $app_path"
    echo "Linked $bin_abs/rolecall to the app (Plugin: $app_path/Contents/Resources/plugin)"
    finish_install "$bin_abs" "$bin_dir"
    return
  fi

  mkdir "$tmp/extract"
  tar -xzf "$tmp/$archive" -C "$tmp/extract"
  [ -f "$tmp/extract/rolecall" ] || fail "archive does not contain the rolecall executable"

  # Replace a previous install, but never delete a directory rolecall did not create.
  if [ -e "$home_dir" ] && [ ! -f "$home_dir/rolecall" ]; then
    fail "$home_dir exists and is not a rolecall install; remove it or set ROLECALL_PREFIX"
  fi
  mkdir -p "$prefix/share" "$bin_dir"
  rm -rf "$home_dir"
  mv "$tmp/extract" "$home_dir"
  chmod 755 "$home_dir/rolecall"

  home_abs=$(CDPATH= cd -- "$home_dir" && pwd)
  bin_abs=$(CDPATH= cd -- "$bin_dir" && pwd)
  ln -sf "$home_abs/rolecall" "$bin_abs/rolecall"

  installed_desktop=0
  if [ "$os" = "linux" ]; then
    install_linux_desktop_assets "$prefix" "$home_abs" "$bin_abs/rolecall"
    if [ -f "$prefix/share/applications/${app_id}.desktop" ]; then
      installed_desktop=1
    fi
  fi

  echo "Installed rolecall to $bin_abs/rolecall (Plugin: $home_abs/plugin)"
  if [ "$installed_desktop" -eq 1 ]; then
    echo "Installed desktop entry to $prefix/share/applications/${app_id}.desktop"
  fi
  finish_install "$bin_abs" "$bin_dir"
}

main "$@"
