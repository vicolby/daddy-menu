#!/bin/bash
# Writes the Daddy Menu cask into a checkout of vicolby/homebrew-tap. It commits and pushes nothing.
# Usage: release/update-tap.sh <tap-dir> <version> <sha256>
set -euo pipefail

if [ "$#" -ne 3 ]; then
  echo "usage: $0 <tap-dir> <version> <sha256>" >&2
  exit 2
fi
TAP=$1
HERE=$(cd "$(dirname "$0")" && pwd)

CASK=$("$HERE/cask.sh" "$2" "$3")
mkdir -p "$TAP/Casks"
printf '%s\n' "$CASK" > "$TAP/Casks/daddy-menu.rb"

