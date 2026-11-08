#!/bin/bash
# Body of `make build`, `make test`, and `make lint`.
# ONLY=all|go|odin (default all). A language with no sources exits 0.
# GNU make 3.81 cannot hold this script in one recipe, so make calls it.
set -euo pipefail

only="${ONLY:-all}"
target="${TARGET:-}"

case "$only" in
  all|go|odin) ;;
  *) echo "ONLY must be all, go, or odin" >&2; exit 2 ;;
esac
case "$target" in
  build|test|lint) ;;
  *) echo "TARGET must be build, test, or lint" >&2; exit 2 ;;
esac

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/daddy-menu.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

# Non-empty file test that stays quiet under `set -e` on bash 3.2.
has_lines() {
  [ -s "$1" ]
}

run_go() {
  : > "$tmp/go-files"
  for d in core sdk extensions tests; do
    if [ -d "$d" ]; then
      find "$d" -type f -name '*.go' ! -path '*/vendor/*' ! -path '*/testdata/*' >> "$tmp/go-files"
    fi
  done
  sort -u "$tmp/go-files" -o "$tmp/go-files"

  if ! has_lines "$tmp/go-files"; then
    echo "go: no sources, skip"
    return 0
  fi
  if ! command -v go >/dev/null 2>&1; then
    echo "go: sources exist but go is not on PATH" >&2
    exit 1
  fi

  if [ "$target" = lint ]; then
    while IFS= read -r f; do
      [ -n "$f" ] || continue
      formatted=$(gofmt -l "$f") || exit 1
      if [ -n "$formatted" ]; then
        printf '%s\n' "$formatted"
        echo "gofmt: $f is not formatted" >&2
        exit 1
      fi
    done < "$tmp/go-files"
  fi

  : > "$tmp/mods"
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    dir=$(dirname "$f")
    mod=""
    while [ "$dir" != "." ]; do
      if [ -f "$dir/go.mod" ]; then
        mod=$dir
        break
      fi
      dir=$(dirname "$dir")
    done
    if [ -z "$mod" ] && [ -f go.mod ]; then
      mod=.
    fi
    if [ -z "$mod" ]; then
      echo "go: $f is not covered by a go.mod" >&2
      exit 1
    fi
    printf '%s\n' "$mod" >> "$tmp/mods"
  done < "$tmp/go-files"
  sort -u "$tmp/mods" -o "$tmp/mods"

  while IFS= read -r mod; do
    [ -n "$mod" ] || continue
    case "$target" in
      lint)
        echo "go vet: $mod"
        ( cd "$mod" && go vet ./... )
        if ! command -v staticcheck >/dev/null 2>&1; then
          echo "go: staticcheck is not on PATH" >&2
          echo "go: install with go install honnef.co/go/tools/cmd/staticcheck@2026.2.2" >&2
          exit 1
        fi
        echo "staticcheck: $mod"
        ( cd "$mod" && staticcheck ./... )
        ;;
      test)
        echo "go test: $mod"
        ( cd "$mod" && go test ./... )
        ;;
      build)
        echo "go build: $mod"
        # -o /dev/null keeps a single main package from writing a binary into the tree.
        ( cd "$mod" && go build -o /dev/null ./... )
        ;;
    esac
  done < "$tmp/mods"
}

# Package dirs are directories that directly contain .odin files.
# `odin build` requires main, so other packages build as libraries.
collect_odin() {
  : > "$tmp/odin-check"
  : > "$tmp/odin-test"
  : > "$tmp/odin-main"
  : > "$tmp/odin-lib"
  for d in shell tests; do
    [ -d "$d" ] || continue
    find "$d" -type d ! -path '*/.*' > "$tmp/odin-dirs"
    while IFS= read -r dir; do
      [ -n "$dir" ] || continue
      has_src=0
      has_test=0
      has_main=0
      for f in "$dir"/*.odin; do
        [ -f "$f" ] || continue
        base=$(basename "$f")
        case "$base" in
          *_test.odin)
            has_test=1
            ;;
          *)
            has_src=1
            if grep -q -E '^main[[:space:]]*::[[:space:]]*proc([[:space:]]|$|\()' "$f"; then
              has_main=1
            fi
            ;;
        esac
      done
      if [ "$has_src" -eq 1 ]; then
        printf '%s\n' "$dir" >> "$tmp/odin-check"
        if [ "$has_main" -eq 1 ]; then
          printf '%s\n' "$dir" >> "$tmp/odin-main"
        else
          printf '%s\n' "$dir" >> "$tmp/odin-lib"
        fi
      fi
      if [ "$has_test" -eq 1 ]; then
        printf '%s\n' "$dir" >> "$tmp/odin-test"
      fi
    done < "$tmp/odin-dirs"
  done
}

require_odin() {
  if ! command -v odin >/dev/null 2>&1; then
    echo "odin: sources exist but odin is not on PATH" >&2
    exit 1
  fi
}

run_odin() {
  collect_odin
  case "$target" in
    lint)
      if ! has_lines "$tmp/odin-check"; then
        if has_lines "$tmp/odin-test"; then
          echo "odin: no non-test sources, skip"
        else
          echo "odin: no sources, skip"
        fi
        return 0
      fi
      require_odin
      while IFS= read -r dir; do
        [ -n "$dir" ] || continue
        echo "odin check: $dir"
        odin check "$dir" -vet -strict-style
      done < "$tmp/odin-check"
      ;;
    test)
      if ! has_lines "$tmp/odin-test" && ! has_lines "$tmp/odin-check"; then
        echo "odin: no sources, skip"
        return 0
      fi
      if ! has_lines "$tmp/odin-test"; then
        echo "odin: no tests, skip"
        return 0
      fi
      require_odin
      while IFS= read -r dir; do
        [ -n "$dir" ] || continue
        echo "odin test: $dir"
        odin test "$dir" -vet -strict-style
      done < "$tmp/odin-test"
      ;;
    build)
      if ! has_lines "$tmp/odin-check"; then
        echo "odin: no sources, skip"
        return 0
      fi
      require_odin
      while IFS= read -r dir; do
        [ -n "$dir" ] || continue
        echo "odin build: $dir"
        out="$tmp/odin-main-bin"
        rm -rf "$out" "${out}.dSYM"
        odin build "$dir" -out:"$out"
        rm -rf "$out" "${out}.dSYM"
      done < "$tmp/odin-main"
      while IFS= read -r dir; do
        [ -n "$dir" ] || continue
        echo "odin build: $dir (lib)"
        out="$tmp/odin-lib.a"
        rm -f "$out"
        # -no-entry-point is required: odin build otherwise demands main.
        odin build "$dir" -build-mode:lib -no-entry-point -out:"$out"
        rm -f "$out"
      done < "$tmp/odin-lib"
      ;;
  esac
}

case "$only" in
  all)
    run_go
    run_odin
    ;;
  go)
    run_go
    ;;
  odin)
    run_odin
    ;;
esac
