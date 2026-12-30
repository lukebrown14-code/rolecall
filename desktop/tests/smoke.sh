#!/bin/sh
# Linux smoke test of the Desktop app in Electron: its screens, then every way a run can end. Run from any directory with Node, Go, Xvfb and Electron's system libraries.
set -eu
cd "$(dirname "$0")/../.."

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM
ulimit -c 0
mkdir -p "$scratch/app" "$scratch/home" "$scratch/config/rolecall" "$scratch/tmp"
export TMPDIR="$scratch/tmp"
cp desktop/package.json desktop/package-lock.json desktop/main.js "$scratch/app/"
cp -R desktop/tests examples/workspace "$scratch/app/"
cp -R examples/workspace "$scratch/app/untouched" # never opened, for lifecycle.js

npm ci --prefix "$scratch/app" --cache "$scratch/npm-cache"
electron="$scratch/app/node_modules/electron"
electron_config_cache="$scratch/electron-cache" node "$electron/install.js"
CGO_ENABLED=0 go build -tags nogui -o "$electron/dist/rolecall" ./cmd/rolecall
CGO_ENABLED=0 go build -tags nogui -ldflags '-X main.version=v9.9.9' \
  -o "$scratch/app/rolecall-other-version" ./cmd/rolecall

export HOME="$scratch/home"
export XDG_CONFIG_HOME="$scratch/config"
export XDG_CACHE_HOME="$scratch/cache"
export XDG_DATA_HOME="$scratch/share"
export XDG_STATE_HOME="$scratch/state"
printf 'workspace = "%s"\n' "$scratch/app/workspace" > "$XDG_CONFIG_HOME/rolecall/config.toml"

# Only for local testing on hosts that block Chromium's sandbox. CI tests with it enabled.
set --
if [ "${ROLECALL_TEST_NO_SANDBOX:-}" = 1 ]; then
  set -- --no-sandbox
fi
timeout 90s xvfb-run -a -s '-screen 0 1440x1000x24' \
  "$electron/dist/electron" "$@" "$scratch/app/tests/smoke.js"
timeout 90s xvfb-run -a -s '-screen 0 1440x1000x24' \
  "$electron/dist/electron" "$@" "$scratch/app/tests/refusal.js"
timeout 420s xvfb-run -a -s '-screen 0 1440x1000x24' \
  node "$scratch/app/tests/lifecycle.js"
