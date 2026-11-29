#!/bin/bash
# Writes the Daddy Menu cask and its README lines into a checkout of vicolby/homebrew-tap. It commits and pushes nothing.
# Usage: release/update-tap.sh <tap-dir> <version> <sha256>
# Idempotent: a README that already names daddy-menu is left alone.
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

README="$TAP/README.md"
if [ ! -f "$README" ]; then
  printf '# homebrew-tap\n' > "$README"
fi
if ! grep -q 'daddy-menu' "$README"; then
  tmp=$(mktemp)
  sed -e 's|^Homebrew casks for \[Baby Menu\](https://github.com/vicolby/baby-menu)\.$|Homebrew casks for [Baby Menu](https://github.com/vicolby/baby-menu) and [Daddy Menu](https://github.com/vicolby/daddy-menu).|' \
      -e 's|^brew install --cask vicolby/tap/baby-menu$|&\nbrew install --cask vicolby/tap/daddy-menu|' \
      "$README" > "$tmp"
  if ! grep -q 'daddy-menu' "$tmp"; then
    # The README no longer has the shape this expects, so add a section rather than guess.
    {
      cat "$README"
      printf '\n## Daddy Menu\n\n```sh\nbrew install --cask vicolby/tap/daddy-menu\n```\n'
    } > "$tmp"
  fi
  if ! grep -q 'Casks/daddy-menu.rb' "$tmp"; then
    printf '`Casks/daddy-menu.rb` is updated automatically by the Daddy Menu release workflow.\n' >> "$tmp"
  fi
  mv "$tmp" "$README"
fi
