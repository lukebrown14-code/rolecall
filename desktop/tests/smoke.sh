#!/bin/sh
# Linux smoke test of the Desktop app in Electron: its screens, then every way a run can end. Run from any directory with Node, Go, Xvfb and Electron's system libraries. Set ROLECALL_TEST_ELECTRON to check a packaged Electron executable.
set -eu
cd "$(dirname "$0")/../.."

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM
ulimit -c 0
mkdir -p "$scratch/app" "$scratch/home" "$scratch/config/rolecall" "$scratch/tmp" "$scratch/downloads-chosen" "$scratch/stand-ins"
export TMPDIR="$scratch/tmp"
cp desktop/package.json desktop/package-lock.json desktop/main.js desktop/menu.js desktop/fuses.mjs "$scratch/app/"
cp -R desktop/tests examples/workspace "$scratch/app/"
cp -R examples/workspace "$scratch/app/untouched" # never opened, for lifecycle.js

npm ci --prefix "$scratch/app" --cache "${NPM_CACHE:-$scratch/npm-cache}"
electron="$scratch/app/node_modules/electron"
electron_config_cache="${ELECTRON_CACHE:-$scratch/electron-cache}" node "$electron/install.js"
node "$scratch/app/fuses.mjs" "$electron/dist/electron"
node "$scratch/app/tests/fuses.mjs" "$electron/dist/electron"
electron_bin=${ROLECALL_TEST_ELECTRON:-"$electron/dist/electron"}
if [ -n "${ROLECALL_TEST_ELECTRON:-}" ]; then
  node "$scratch/app/tests/fuses.mjs" "$electron_bin"
fi
node --test "$scratch/app/tests/menu.test.js"
CGO_ENABLED=0 go build -tags nogui -o "$electron/dist/rolecall" ./cmd/rolecall
CGO_ENABLED=0 go build -tags nogui -ldflags '-X main.version=v9.9.9' \
  -o "$scratch/app/rolecall-other-version" ./cmd/rolecall

export HOME="$scratch/home"
export XDG_CONFIG_HOME="$scratch/config"
export XDG_CACHE_HOME="$scratch/cache"
export XDG_DATA_HOME="$scratch/share"
export XDG_STATE_HOME="$scratch/state"
printf 'workspace = "%s"\ndownloads = "%s"\ntheme = "dark"\n' \
  "$scratch/app/workspace" "$scratch/downloads-missing" > "$XDG_CONFIG_HOME/rolecall/config.toml"
cat > "$scratch/stand-ins/gdbus" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >> "$ROLECALL_TEST_REVEAL_LOG"
EOF
chmod +x "$scratch/stand-ins/gdbus"
export PATH="$scratch/stand-ins:$PATH"
export ROLECALL_TEST_DOWNLOADS="$scratch/downloads-chosen"
export ROLECALL_TEST_REVEAL_LOG="$scratch/reveal.log"

# Only for local testing on hosts that block Chromium's sandbox. CI tests with it enabled.
set --
if [ "${ROLECALL_TEST_NO_SANDBOX:-}" = 1 ]; then
  set -- --no-sandbox
fi
export ROLECALL_TEST_ORIGINS="$scratch/origins"
mkfifo "$scratch/network"
node "$scratch/app/tests/network.mjs" "$ROLECALL_TEST_ORIGINS" < "$scratch/network" &
reader=$!
timeout 90s xvfb-run -a -s '-screen 0 1440x1000x24' \
  "$electron_bin" "$@" --log-net-log="$scratch/network" "$scratch/app/tests/smoke.js"
wait "$reader"
timeout 90s xvfb-run -a -s '-screen 0 1440x1000x24' \
  "$electron_bin" "$@" "$scratch/app/tests/refusal.js"
timeout 420s xvfb-run -a -s '-screen 0 1440x1000x24' \
  node "$scratch/app/tests/lifecycle.js"
