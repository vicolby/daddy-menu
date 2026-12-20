#!/bin/bash
# Prints the file(1) line ("<path>: Mach-O ...") of every Mach-O file under a directory.
# Usage: release/macho.sh <dir>
# The bundled toolchain holds thousands of source files, and classifying their text is most of what file(1) spends.
# A Mach-O file is recognized by its magic number, which none of the skipped text tests decide, so the Mach-O lines
# are the same as a full classification prints.
set -euo pipefail
if [ "$#" -ne 1 ]; then echo "usage: $0 <dir>" >&2; exit 2; fi
find "$1" -type f -exec file -N -e ascii -e encoding -e tokens {} + | { grep 'Mach-O' || [ "$?" -eq 1 ]; }
