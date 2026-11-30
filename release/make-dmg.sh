#!/bin/bash
# Packages an app bundle into a compressed DMG.
# Usage: release/make-dmg.sh <app-bundle> <volume-name> <out.dmg>
# A private TMPDIR scopes scratch-image cleanup to this invocation, so concurrent packaging
# does not detach another invocation's images. Bounded retries allow transient "Resource busy"
# failures to recover without retrying persistent failures indefinitely.
set -euo pipefail
if [ "$#" -ne 3 ]; then echo "usage: $0 <app-bundle> <volume-name> <out.dmg>" >&2; exit 2; fi
SRC=$1 NAME=$2 OUT=$3
MAX_TRIES=4
WORK=$(mktemp -d "${TMPDIR:-/tmp}/dm-dmg.XXXXXX")
WORK=$(cd "$WORK" && pwd -P)

# Detach every device whose backing image is under $WORK. Prints nothing when none is attached.
detach_leaks() {
  local dev
  hdiutil info | awk -v w="$WORK/" '/^image-path/ {inw = index($0, w) > 0} /^\/dev\/disk[0-9]+[ \t]/ && inw {print $1}' | sort -u |
    while IFS= read -r dev; do
      hdiutil detach "$dev" -quiet 2>/dev/null || hdiutil detach "$dev" -force -quiet 2>/dev/null || true
    done
}
trap 'detach_leaks; rm -rf "$WORK"' EXIT

try=1
while :; do
  rm -f "$OUT"
  if err=$(TMPDIR="$WORK" hdiutil create -volname "$NAME" -srcfolder "$SRC" -ov -format UDZO "$OUT" 2>&1 >/dev/null); then
    exit 0
  fi
  if [ "$try" -ge "$MAX_TRIES" ]; then
    echo "make-dmg: hdiutil create failed on try $try of $MAX_TRIES, giving up: $err" >&2
    exit 1
  fi
  echo "make-dmg: hdiutil create failed on try $try of $MAX_TRIES ($err); detaching leaked scratch volumes and retrying" >&2
  detach_leaks
  sleep $((try * 2))
  try=$((try + 1))
done
