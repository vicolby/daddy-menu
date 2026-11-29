#!/bin/bash
# Prints the Homebrew cask for a release. Usage: release/cask.sh <version> <sha256>
# The cask follows baby-menu's: it installs the app and the toolchain formulae module builds need (TinyGo, Go, Binaryen), quits it on uninstall,
# and strips the quarantine attribute because the app is ad-hoc signed, not notarized, so Gatekeeper would refuse it.
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: $0 <version> <sha256>" >&2
  exit 2
fi
VERSION=$1 SHA256=$2
printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || { echo "version must be x.y.z, got '$VERSION'" >&2; exit 1; }
printf '%s' "$SHA256" | grep -Eq '^[0-9a-f]{64}$' || { echo "sha256 must be 64 lowercase hex digits" >&2; exit 1; }

# The cask's macOS requirement must be the Makefile's MACOS_MIN. Add a row here when MACOS_MIN moves.
ROOT=$(cd "$(dirname "$0")/.." && pwd)
MACOS_MIN=$(sed -n 's/^MACOS_MIN := //p' "$ROOT/Makefile")
case "$MACOS_MIN" in
  26.0) MACOS_NAME=tahoe ;;
  *) echo "no Homebrew macOS name for MACOS_MIN=$MACOS_MIN; add it to release/cask.sh" >&2; exit 1 ;;
esac

sed -e "s/@VERSION@/$VERSION/g" -e "s/@SHA256@/$SHA256/g" -e "s/@MACOS_NAME@/$MACOS_NAME/g" <<'CASK_EOF'
cask "daddy-menu" do
  version "@VERSION@"
  sha256 "@SHA256@"

  url "https://github.com/vicolby/daddy-menu/releases/download/v#{version}/Daddy-Menu-#{version}-arm64.dmg"
  name "Daddy Menu"
  desc "Menu-bar app that builds its own widgets"
  homepage "https://github.com/vicolby/daddy-menu"

  depends_on arch: :arm64
  depends_on macos: :@MACOS_NAME@
  depends_on cask: "claude-code"
  depends_on formula: "binaryen"
  depends_on formula: "go"
  depends_on formula: "tinygo"

  app "Daddy Menu.app"
  uninstall quit: "com.github.vicolby.daddy-menu"

  caveats <<~EOS
    Daddy Menu asks the Claude Code CLI for widgets. Run `claude` once in a terminal and sign in before you ask for one.
  EOS

  postflight do
    system_command "/usr/bin/xattr",
                   args: ["-cr", "#{appdir}/Daddy Menu.app"],
                   must_succeed: false
  end
end
CASK_EOF
