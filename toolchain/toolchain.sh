#!/bin/bash
# Installs and checks the pinned build toolchain listed in pins.txt.
#
#   toolchain.sh install   download, verify, and install every pinned tool; reinstall when the recorded sha differs or an executable is missing
#   toolchain.sh check     fail unless every pinned executable is present and the tools first on PATH are the pinned versions
#   toolchain.sh bin       print the directory of wrappers to put first on PATH
#   toolchain.sh bundle D  copy the pinned Go, TinyGo, and wasm-opt, trimmed to what a wasip1 module build needs, into directory D
#                          as D/go, D/tinygo, and D/binaryen; the release app bundle carries them in Contents/Resources/toolchain
#
# Tools live under ~/.local/share/daddy-menu/toolchain in one directory per name and version.
# bin/ holds a wrapper per executable, so a version bump never leaves a stale binary on PATH, and the installed tools need no network.
# install writes only there; bundle also writes to its destination directory. The caller's PATH is never changed.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
pins="$here/pins.txt"
home="$HOME/.local/share/daddy-menu/toolchain"
setup="make setup"
tmp=""
trap 'rm -rf "$tmp"' EXIT

# exe_of prints the executables a pinned tool provides, as paths relative to its install directory.
exe_of() {
	case "$1" in
	go) echo bin/go bin/gofmt ;;
	staticcheck) echo staticcheck ;;
	odin) echo odin ;;
	tinygo) echo bin/tinygo ;;
	binaryen) echo bin/wasm-opt ;;
	shellcheck) echo shellcheck ;;
	*) echo "toolchain: no executable known for $1" >&2; return 1 ;;
	esac
}

# version_of runs the tool's own version command and prints what it reports.
version_of() {
	case "$1" in
	go) go version ;;
	staticcheck) staticcheck -version ;;
	odin) odin version ;;
	tinygo) tinygo version ;;
	binaryen) wasm-opt --version ;;
	shellcheck) shellcheck --version | sed -n 2p ;;
	esac 2>&1 | head -n 1
}

# each_pin calls "$@" with name, version, reports, sha256, url for every pin.
each_pin() {
	local name version reports sha url
	while read -r name version reports sha url; do
		case "$name" in '' | '#'*) continue ;; esac
		"$@" "$name" "$version" "$reports" "$sha" "$url"
	done <"$pins"
}

install_one() {
	local name=$1 version=$2 sha=$4 url=$5 dir="$home/$1-$2" exe complete
	if [ -f "$dir/.installed" ] && [ "$(cat "$dir/.installed")" = "$sha" ]; then
		complete=0
		for exe in $(exe_of "$name"); do
			complete=1
			[ -x "$dir/$exe" ] || { complete=0; break; }
		done
		if [ "$complete" = 1 ]; then
			echo "$name $version: already installed"
			return
		fi
	fi
	[ "$(uname -s)-$(uname -m)" = Darwin-arm64 ] || { echo "toolchain: the pinned archives are for macOS arm64" >&2; return 1; }
	mkdir -p "$home"
	tmp=$(mktemp -d "$home/.install.XXXXXX")
	echo "$name $version: downloading $url"
	curl -fsSL -o "$tmp/archive.tar.gz" "$url"
	echo "$sha  $tmp/archive.tar.gz" | shasum -a 256 -c - >/dev/null || { echo "toolchain: $name archive does not match the pinned sha256 $sha" >&2; return 1; }
	mkdir "$tmp/root"
	tar -xzf "$tmp/archive.tar.gz" -C "$tmp/root" --strip-components=1
	for exe in $(exe_of "$name"); do test -x "$tmp/root/$exe" || { echo "toolchain: $name archive has no $exe" >&2; return 1; }; done
	printf '%s\n' "$sha" >"$tmp/root/.installed"
	rm -rf "$dir"
	mv "$tmp/root" "$dir"
	rm -rf "$tmp"
	echo "$name $version: installed"
}

# wrap_one rewrites the bin/ wrappers, which are cheap and keep them pointing at the pinned version.
wrap_one() {
	local exe
	mkdir -p "$home/bin"
	for exe in $(exe_of "$1"); do
		printf '#!/bin/sh\nexec "%s" "$@"\n' "$home/$1-$2/$exe" >"$home/bin/$(basename "$exe")"
		chmod +x "$home/bin/$(basename "$exe")"
	done
}

check_one() {
	local name=$1 version=$2 reports=$3 found exe
	for exe in $(exe_of "$name"); do
		if [ ! -x "$home/$name-$version/$exe" ] || [ ! -x "$home/bin/$(basename "$exe")" ]; then
			echo "toolchain: $name must be $version (reports $reports) but found: missing $(basename "$exe")" >&2
			bad=1
		fi
	done
	if ! found=$(version_of "$name" 2>&1); then found="not found on PATH"; fi
	case "$found" in
	*"$reports"*) ;;
	*)
		echo "toolchain: $name must be $version (reports $reports) but found: ${found:-no output}" >&2
		bad=1
		;;
	esac
}

# bundle_one copies one pinned tool into $dest and trims what a wasip1 module build never reads.
# The tool is installed first, which verifies its archive against the pinned sha256, so a bundle never holds unpinned bytes.
bundle_one() {
	local name=$1 version=$2 target
	case "$name" in
	go) target=go ;;
	tinygo) target=tinygo ;;
	binaryen) target=binaryen ;;
	*) return 0 ;;
	esac
	install_one "$@" >&2
	rm -rf "${dest:?}/$target"
	ditto "$home/$name-$version" "$dest/$target"
	rm -f "$dest/$target/.installed"
	case "$name" in
	go)
		rm -rf "$dest/go/test" "$dest/go/doc" "$dest/go/misc" "$dest/go/api"
		# The race detector's objects are never linked into a TinyGo build, and the bundle is arm64 only.
		find "$dest/go/src/runtime/race" -name '*.syso' -delete
		;;
	tinygo)
		# src/device holds the register definitions of microcontroller targets, almost 900 MB; TinyGo only checks that device/arm/arm.go exists
		# to accept its root. The other lib entries are for native and microcontroller targets.
		find "$dest/tinygo/src/device" -mindepth 1 -maxdepth 1 -type d ! -name arm -exec rm -rf {} +
		for d in nrfx mingw-w64 CMSIS musl macos-minimal-sdk; do rm -rf "$dest/tinygo/lib/$d"; done
		;;
	binaryen)
		# Only wasm-opt and the library it links are used.
		find "$dest/binaryen/bin" -type f ! -name wasm-opt -delete
		rm -rf "$dest/binaryen/include"
		;;
	esac
	find "$dest/$target" -type d -name testdata -prune -exec rm -rf {} +
}

case "${1:-}" in
install)
	each_pin install_one
	each_pin wrap_one
	echo "toolchain: installed under $home; 'make' uses it without changing PATH"
	;;
check)
	bad=0
	PATH="$home/bin:$PATH"
	each_pin check_one
	if [ "$bad" != 0 ]; then
		echo "toolchain: run '$setup' to install the pinned toolchain under $home" >&2
		exit 1
	fi
	;;
bin) echo "$home/bin" ;;
bundle)
	dest=${2:?usage: toolchain.sh bundle <dir>}
	mkdir -p "$dest"
	dest=$(cd "$dest" && pwd)
	each_pin bundle_one
	;;
*)
	echo "usage: toolchain.sh install|check|bin|bundle <dir>" >&2
	exit 2
	;;
esac
