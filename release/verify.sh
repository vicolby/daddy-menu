#!/bin/bash
# Verifies a release DMG without publishing it: mounts it and checks the app inside.
# Usage: release/verify.sh <dmg> <version> <bundle-id> <macos-min>
# The checks are the ones baby-menu's release runs on its DMG (ad-hoc signature, bundle id, version, architectures)
# plus the ones that keep a dev build out of a release: no dev identity, no DEV_TAGS core, no test-driver shell.
# It ends by launching the packaged shell from the mounted DMG with a private HOME and waiting for it to connect to its core.
set -euo pipefail

if [ "$#" -ne 4 ]; then
  echo "usage: $0 <dmg> <version> <bundle-id> <macos-min>" >&2
  exit 2
fi
DMG=$1 VERSION=$2 BUNDLE_ID=$3 MACOS_MIN=$4

fail() { echo "verify-release: $*" >&2; exit 1; }

test -f "$DMG" || fail "no DMG at $DMG"

WORK=$(mktemp -d "${TMPDIR:-/tmp}/dm-verify.XXXXXX")
MOUNT="$WORK/mnt"
SHELL_PID=
mkdir -p "$MOUNT"
# shellcheck disable=SC2329 # the EXIT trap below runs it
cleanup() {
  local detached=false
  if [ -n "$SHELL_PID" ]; then kill "$SHELL_PID" 2>/dev/null || true; wait "$SHELL_PID" 2>/dev/null || true; fi
  pkill -f "$MOUNT/" 2>/dev/null || true
  # A just-killed shell or Spotlight can still hold the volume for a moment: retry the detach, bounded, then force it.
  for _ in 1 2 3 4 5; do
    if hdiutil detach "$MOUNT" -quiet 2>/dev/null; then detached=true; break; fi
    sleep 1
  done
  [ "$detached" = true ] || hdiutil detach "$MOUNT" -force -quiet 2>/dev/null || true
  rm -rf "$WORK"
}
trap cleanup EXIT

hdiutil attach "$DMG" -readonly -nobrowse -mountpoint "$MOUNT" >/dev/null
APP="$MOUNT/Daddy Menu.app"
PLIST="$APP/Contents/Info.plist"
SHELL_BIN="$APP/Contents/MacOS/shell"
CORE_BIN="$APP/Contents/MacOS/core"
test -d "$APP" || fail "the DMG holds no Daddy Menu.app"
test -x "$SHELL_BIN" || fail "no shell executable"
test -x "$CORE_BIN" || fail "no core executable"

# Only the shell, the core, and the build toolchain are in the bundle (ARCHITECTURE.md, Security boundaries).
TOOLS="$APP/Contents/Resources/toolchain"
EXTRA=$(cd "$APP/Contents" && find . -type f ! -path './_CodeSignature/*' ! -path './MacOS/shell' ! -path './MacOS/core' ! -path './Info.plist' ! -path './Resources/toolchain/*' | sort)
test -z "$EXTRA" || fail "unexpected files in the bundle: $EXTRA"

# Identity and version.
plist() { plutil -extract "$1" raw -o - "$PLIST"; }
test "$(plist CFBundleIdentifier)" = "$BUNDLE_ID" || fail "bundle id is $(plist CFBundleIdentifier), want $BUNDLE_ID"
case "$(plist CFBundleIdentifier)$(plist CFBundleName)$(plist CFBundleDisplayName)" in
  *[Dd]ev*) fail "the Info.plist carries a dev identity" ;;
esac
test "$(plist CFBundleShortVersionString)" = "$VERSION" || fail "app version is $(plist CFBundleShortVersionString), want $VERSION"
test "$(plist CFBundleVersion)" = "$VERSION" || fail "build version is $(plist CFBundleVersion), want $VERSION"
test "$(plist LSMinimumSystemVersion)" = "$MACOS_MIN" || fail "LSMinimumSystemVersion is $(plist LSMinimumSystemVersion), want $MACOS_MIN"

# Architecture and deployment target: arm64 only, and each executable targets exactly the declared macOS floor.
for bin in "$SHELL_BIN" "$CORE_BIN"; do
  test "$(lipo -archs "$bin")" = "arm64" || fail "$bin is $(lipo -archs "$bin"), want arm64"
  MINOS=$(otool -l "$bin" | awk '/LC_BUILD_VERSION/ {f=1} f && $1=="minos" {print $2; exit}')
  test "$MINOS" = "$MACOS_MIN" || fail "$bin targets macOS $MINOS, want $MACOS_MIN"
done

# Signature: ad-hoc, sealed over the whole bundle, with the release identity on the bundle and the core.
codesign --verify --deep --strict --verbose=2 "$APP"
SIG=$(codesign -d --verbose=4 "$APP" 2>&1)
grep -Fq "Identifier=$BUNDLE_ID" <<<"$SIG" || fail "the bundle signature does not carry Identifier=$BUNDLE_ID"
grep -Fq "Signature=adhoc" <<<"$SIG" || fail "the bundle is not ad-hoc signed"
grep -Fq "Info.plist entries=" <<<"$SIG" || fail "the signature does not bind Info.plist"
codesign --verify --strict --verbose=2 "$CORE_BIN"
CORE_SIG=$(codesign -d --verbose=4 "$CORE_BIN" 2>&1)
grep -Fq "Signature=adhoc" <<<"$CORE_SIG" || fail "the core is not ad-hoc signed"
grep -Fq "Identifier=$BUNDLE_ID.core" <<<"$CORE_SIG" || fail "the core signature does not carry Identifier=$BUNDLE_ID.core"

# The bundled toolchain: every executable and library in it is arm64 and signed, and the tools run from the mounted DMG,
# under a minimal environment with only the bundle on PATH, and report the pinned versions.
ROOT=$(cd "$(dirname "$0")/.." && pwd)
pinned() { awk -v n="$1" '$1 == n {print $3}' "$ROOT/toolchain/pins.txt"; }
MACHO=$("$(dirname "$0")/macho.sh" "$TOOLS")
while IFS= read -r exe; do
  test "$(lipo -archs "$exe")" = "arm64" || fail "$exe is $(lipo -archs "$exe"), want arm64"
  codesign --verify --strict "$exe" 2>/dev/null || fail "$exe is not validly signed"
done < <(sed -En 's/^(.*): Mach-O .*(executable|dynamically linked shared library).*/\1/p' <<<"$MACHO")
if grep -q "Mach-O.*x86_64" <<<"$MACHO"; then fail "the bundled toolchain holds an x86_64 binary"; fi
TOOL_PATH="$TOOLS/tinygo/bin:$TOOLS/go/bin:$TOOLS/binaryen/bin:/usr/bin:/bin"
TOOL_HOME="$WORK/toolhome"
mkdir -p "$TOOL_HOME"
tool_env() { env -i HOME="$TOOL_HOME" PATH="$TOOL_PATH" GOROOT="$TOOLS/go" TINYGOROOT="$TOOLS/tinygo" WASMOPT="$TOOLS/binaryen/bin/wasm-opt" GOTOOLCHAIN=local GOENV=off "$@"; }
check_tool() { # name executable argument
  local want got
  want=$(pinned "$1")
  got=$(tool_env "$2" "$3" 2>&1 | head -n 1)
  case "$got" in *"$want"*) ;; *) fail "the bundled $1 reports '$got', want it to contain '$want'" ;; esac
}
check_tool go "$TOOLS/go/bin/go" version
check_tool tinygo "$TOOLS/tinygo/bin/tinygo" version
check_tool binaryen "$TOOLS/binaryen/bin/wasm-opt" --version
# A build from the read-only mount proves TinyGo needs nothing but the bundle and never writes into it.
MOD="$WORK/mod"
mkdir -p "$MOD"
printf 'module example.com/probe\n\ngo 1.25\n' >"$MOD/go.mod"
printf 'package main\n\nfunc main() {}\n\n//go:wasmexport answer\nfunc answer() uint32 { return 42 }\n' >"$MOD/main.go"
(cd "$MOD" && tool_env "$TOOLS/tinygo/bin/tinygo" build -target=wasip1 -buildmode=c-shared -no-debug -o "$WORK/probe.wasm" .) >"$WORK/probe.log" 2>&1 || { cat "$WORK/probe.log" >&2; fail "the bundled toolchain could not build a module"; }
test "$(head -c 4 "$WORK/probe.wasm" | od -An -tx1 | tr -d ' ')" = "0061736d" || fail "the bundled toolchain built something that is not Wasm"
echo "verify-release: the bundled toolchain runs from the DMG and builds a module"

# No dev build: the dev trigger is compiled out of the core, and the test driver out of the shell (tests/e2e/doc.go).
if grep -aq "DM_DEV_TRIGGER" "$CORE_BIN"; then fail "the core was built with the devtrigger tag"; fi
if grep -aq "open-popover" "$SHELL_BIN"; then fail "the shell was built with DM_TEST_DRIVER"; fi

# Launch the packaged app. A private HOME keeps its state, and any login item or preference, off this machine.
HOME_DIR="$WORK/home"
mkdir -p "$HOME_DIR"
LOG="$WORK/shell.log"
HOME="$HOME_DIR" TMPDIR="${TMPDIR:-/tmp}" "$SHELL_BIN" >"$LOG" 2>&1 &
SHELL_PID=$!
for _ in $(seq 1 120); do
  if grep -q "shell: connected to core" "$LOG"; then
    echo "verify-release: ok, $DMG launched and connected to its core"
    exit 0
  fi
  kill -0 "$SHELL_PID" 2>/dev/null || { cat "$LOG" >&2; fail "the packaged shell exited before connecting to its core"; }
  sleep 0.5
done
cat "$LOG" >&2
fail "the packaged shell did not connect to its core within 60 seconds"
