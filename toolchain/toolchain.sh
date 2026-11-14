#!/bin/bash
# Installs and checks the pinned build toolchain listed in pins.txt.
#
#   toolchain.sh install   download, verify, and install every pinned tool; reinstall when the recorded sha differs or an executable is missing
#   toolchain.sh check     fail unless every pinned executable is present and the tools first on PATH are the pinned versions
#   toolchain.sh bin       print the directory of wrappers to put first on PATH
#
# Tools live under ~/.local/share/daddy-menu/toolchain in one directory per name and version.
# bin/ holds a wrapper per executable, so a version bump never leaves a stale binary on PATH, and the installed tools need no network.
# Nothing outside that directory is written and the caller's PATH is never changed.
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
*)
	echo "usage: toolchain.sh install|check|bin" >&2
	exit 2
	;;
esac
