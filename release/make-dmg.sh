#!/bin/bash
# Packages an app bundle into a compressed DMG: the same `hdiutil create -srcfolder` image as always, made reliable.
# Usage: release/make-dmg.sh <app-bundle> <volume-name> <out.dmg>
# `hdiutil create -srcfolder` attaches a scratch image as /Volumes/<volume-name> and detaches it again. That intermittently
# fails with "Resource busy" (issue 92), most often when another create of the same volume name overlaps, or a leaked scratch
# attach from an earlier failed try still holds the name. So the scratch image lives in a private directory, and a failed try
# detaches whatever it left attached there, says why it is retrying, and tries again, at most MAX_TRIES times.
set -euo pipefail
if [ "$#" -ne 3 ]; then echo "usage: $0 <app-bundle> <volume-name> <out.dmg>" >&2; exit 2; fi
SRC=$1 NAME=$2 OUT=$3
MAX_TRIES=${DMG_MAX_TRIES:-4}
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
  err=$(grep -v "is deprecated" <<<"$err" || true)
  if [ "$try" -ge "$MAX_TRIES" ]; then
    echo "make-dmg: hdiutil create failed on try $try of $MAX_TRIES, giving up: $err" >&2
    exit 1
  fi
  echo "make-dmg: hdiutil create failed on try $try of $MAX_TRIES ($err); detaching leaked scratch volumes and retrying" >&2
  detach_leaks
  sleep $((try * 2))
  try=$((try + 1))
done
