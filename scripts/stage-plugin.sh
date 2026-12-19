#!/bin/sh
# Stage the bundled Rolecall Plugin into <dest-dir>/plugin using packaging/plugin-files.txt.
# Shared across release tarballs, OS packages (Arch PKGBUILD), and macOS bundles so every
# packaged copy ships the exact same Plugin files (and never plugin/tests or bytecode caches).
set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo "usage: $0 <dest-dir>" >&2
  exit 2
fi

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
manifest="$repo_root/packaging/plugin-files.txt"
dest="$1"

[ -f "$manifest" ] || { echo "stage-plugin: missing manifest $manifest" >&2; exit 1; }

copy_file() {
  src="$1"
  rel="$2"
  mkdir -p "$dest/$(dirname -- "$rel")"
  cp -p "$src" "$dest/$rel"
}

while IFS= read -r pattern || [ -n "$pattern" ]; do
  case "$pattern" in
    "" | \#*) continue ;;
    */\*\*)
      dir="${pattern%/\*\*}"
      [ -d "$repo_root/$dir" ] || { echo "stage-plugin: missing directory $dir" >&2; exit 1; }
      (
        cd "$repo_root"
        find "$dir" -type f ! -path '*/__pycache__/*' ! -path '*/.pytest_cache/*' ! -name '*.pyc'
      ) | while IFS= read -r rel; do
        copy_file "$repo_root/$rel" "$rel"
      done
      ;;
    *\**)
      dir=$(dirname -- "$pattern")
      glob=$(basename -- "$pattern")
      [ -d "$repo_root/$dir" ] || { echo "stage-plugin: missing directory $dir" >&2; exit 1; }
      matched=0
      for src in "$repo_root/$dir"/$glob; do
        [ -f "$src" ] || continue
        matched=1
        copy_file "$src" "$dir/$(basename -- "$src")"
      done
      [ "$matched" -eq 1 ] || { echo "stage-plugin: pattern matched no files: $pattern" >&2; exit 1; }
      ;;
    *)
      [ -f "$repo_root/$pattern" ] || { echo "stage-plugin: missing file $pattern" >&2; exit 1; }
      copy_file "$repo_root/$pattern" "$pattern"
      ;;
  esac
done < "$manifest"
