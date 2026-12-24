# build, test, and lint. A language with no sources is skipped.

GO_DIRS := $(strip $(foreach d,core sdk extensions tests,$(if $(shell find $(d) -name '*.go' 2>/dev/null),$(d))))
ODIN_PKGS := $(sort $(patsubst %/,%,$(dir $(shell find shell tests -name '*.odin' 2>/dev/null))))
ODIN_VET := -vet -strict-style
GENERATED := wire/codec.odin abi/codec.odin
SHELL_SCRIPTS := $(wildcard release/*.sh) toolchain/toolchain.sh

# The pinned toolchain (toolchain/pins.txt) is put first on PATH. Every target except setup runs the toolchain check first.
TOOLCHAIN := toolchain/toolchain.sh
export PATH := $(shell $(TOOLCHAIN) bin):$(PATH)

# DEV_TAGS are the Go build tags of the dev app bundle. A release build never sets them.
# What the tag adds, and how a test uses it, is documented in tests/e2e/doc.go.
DEV_TAGS := devtrigger

# BUNDLE is the unsigned dev app bundle. It carries a dev identity and is never installed or set as a login item.
BUNDLE ?= build/DaddyMenuDev.app

# The release app bundle is what a user installs: no DEV_TAGS, no test driver, the release identity, and an ad-hoc signature.
# MACOS_MIN is the oldest macOS the release supports. It is the version CI builds and tests on, because nothing older is proven.
# It sets the Mach-O deployment target of the shell and the core, LSMinimumSystemVersion, and the cask's macOS requirement (release/cask.sh reads it).
# VERSION (x.y.z, no leading v) has no default: a release is always asked for by number.
RELEASE_ID := com.github.vicolby.daddy-menu
MACOS_MIN := 26.0
RELEASE_BUNDLE ?= build/Daddy Menu.app
RELEASE_DMG ?= build/Daddy-Menu-$(VERSION)-arm64.dmg

.PHONY: setup check-toolchain build bundle release-bundle release-dmg verify-release test test-rest test-pkgs test-race test-budget lint generate check-codegen

# Bare make lints. setup must be asked for by name.
.DEFAULT_GOAL := lint

# setup installs the pinned toolchain under ~/.local/share/daddy-menu/toolchain; run it once per machine and again after a pin changes.
setup:
	@$(TOOLCHAIN) install

check-toolchain:
	@$(TOOLCHAIN) check

lint: check-toolchain
ifeq ($(GO_DIRS),)
	@echo "go: no sources, skip"
else
	@test -z "$$(gofmt -l $(GO_DIRS))" || { gofmt -l $(GO_DIRS); echo "gofmt: files above are not formatted" >&2; exit 1; }
	@for d in $(GO_DIRS); do (cd $$d && go vet ./... && staticcheck ./...) || exit 1; done
	@# The development trigger only compiles with its tag, so the untagged pass above never sees it.
	@(cd core && go vet -tags $(DEV_TAGS) ./cmd/core && staticcheck -tags $(DEV_TAGS) ./cmd/core)
endif
ifeq ($(ODIN_PKGS),)
	@echo "odin: no sources, skip"
else
	@for p in $(ODIN_PKGS); do odin check $$p $(ODIN_VET) -no-entry-point || exit 1; done
	@odin check shell $(ODIN_VET) -define:DM_TEST_DRIVER=true
endif
	@# Through sh so the pinned PATH above finds shellcheck; make resolves a bare command against its own PATH.
	@sh -c 'shellcheck "$$@"' sh $(SHELL_SCRIPTS)
	@$(MAKE) check-codegen

# test runs every Go module and Odin package even after one fails, then fails if any did, so one flake never hides another language's result.
TEST_FAILED := build/.test-failed
# TEST_SKIP is a regular expression for the import paths the Go run leaves out. It matches nothing for `make test`; test-rest sets it.
TEST_SKIP ?= ^$$
test: check-toolchain
	@mkdir -p build && rm -f $(TEST_FAILED)
ifeq ($(GO_DIRS),)
	@echo "go: no sources, skip"
else
	@for d in $(GO_DIRS); do (cd $$d && \
		pkgs=$$(go list ./...) && \
		pkgs=$$(printf '%s\n' "$$pkgs" | awk -v skip='$(TEST_SKIP)' 'NF && $$0 !~ skip') && \
		{ [ -z "$$pkgs" ] || go test -timeout 30m $$pkgs; }) || echo $$d >> $(TEST_FAILED); done
endif
ifeq ($(ODIN_PKGS),)
	@echo "odin: no sources, skip"
else
	@mkdir -p build
	@for p in $(ODIN_PKGS); do odin test $$p $(ODIN_VET) -out:build/test-$$(printf '%s' $$p | tr / -) || echo $$p >> $(TEST_FAILED); done
endif
	@if [ -s $(TEST_FAILED) ]; then echo "test: failed in:" >&2; sed 's/^/  /' $(TEST_FAILED) >&2; rm -f $(TEST_FAILED); exit 1; fi
	@rm -f $(TEST_FAILED)

# See docs/development.md for running the suite in parts and maintaining CI coverage.
SLOW_TEST_PKGS := e2e registry
# The target-specific TEST_SKIP below reaches test, its prerequisite.
test-rest: TEST_SKIP := /tests/($(shell printf '%s' '$(SLOW_TEST_PKGS)' | tr ' ' '|'))$$
test-rest: test

# test-pkgs runs the named packages of the tests module, for example make test-pkgs PKGS=e2e.
test-pkgs: check-toolchain
	@test -n "$(PKGS)" || { echo "PKGS must name packages of the tests module" >&2; exit 1; }
	@(cd tests && go test -timeout 30m $(addprefix ./,$(PKGS)))

# test-race runs the Go packages that own concurrency under the race detector.
RACE_PKGS := ./registry/... ./turn/... ./exthost/... ./watcher/...
test-race: check-toolchain
	@(cd tests && go test -race -timeout 30m $(RACE_PKGS))

# test-budget runs the packaged-app budget test (tests/budget): it builds the release bundle, launches it with ten widgets
# on the real menu bar, and holds the memory and idle wakeup budgets to what the kernel accounts to it. It needs a GUI
# session and the permissions of the native UI tests, which no CI job has, so `make test` and CI skip it; see
# docs/development.md. It runs verbose because the known-failing idle wakeup check reports through the log.
test-budget: check-toolchain
	@(cd tests && DM_NATIVE_UI_TEST=1 go test -v -count=1 -timeout 30m ./budget)

build: check-toolchain
ifeq ($(GO_DIRS),)
	@echo "go: no sources, skip"
else
	@mkdir -p build
	@# Extension view modules are Wasm built by the core, so their main packages are only compiled here.
	@for d in $(GO_DIRS); do (cd $$d && if [ $$d != extensions ] && go list -f '{{.Name}}' ./... | grep -qx main; then go build -o $(CURDIR)/build/ ./...; else go build ./...; fi) || exit 1; done
endif
ifeq ($(wildcard shell/*.odin),)
	@echo "odin: no shell sources, skip"
else
	@mkdir -p build && odin build shell $(ODIN_VET) -out:build/shell
endif

bundle: check-toolchain
	@case "$(BUNDLE)" in *.app) ;; *) echo "BUNDLE must name a .app directory" >&2; exit 1;; esac
	@rm -rf "$(BUNDLE)" && mkdir -p "$(BUNDLE)/Contents/MacOS"
	@cp shell/bundle/Info.plist "$(BUNDLE)/Contents/Info.plist"
	@bundle=$$(cd "$(BUNDLE)" && pwd) && cd core && go build -tags $(DEV_TAGS) -o "$$bundle/Contents/MacOS/core" ./cmd/core
	@odin build shell $(ODIN_VET) -define:DM_TEST_DRIVER=true -out:"$(BUNDLE)/Contents/MacOS/shell"

# release-bundle builds the release app bundle and ad-hoc signs it. The shell is built without DM_TEST_DRIVER and the core without DEV_TAGS.
# Contents/Resources/toolchain carries the pinned Go, TinyGo, and wasm-opt (toolchain/pins.txt, checksum-verified by toolchain.sh), arm64 only.
# The bundle is signed inside out: every bundled Mach-O file first, then the core, then the bundle, which seals them and Info.plist.
release-bundle: check-toolchain
	@printf '%s' "$(VERSION)" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$$' || { echo "VERSION must be x.y.z, got '$(VERSION)'" >&2; exit 1; }
	@case "$(RELEASE_BUNDLE)" in *.app) ;; *) echo "RELEASE_BUNDLE must name a .app directory" >&2; exit 1;; esac
	@rm -rf "$(RELEASE_BUNDLE)" && mkdir -p "$(RELEASE_BUNDLE)/Contents/MacOS"
	@cp shell/bundle/Info.release.plist "$(RELEASE_BUNDLE)/Contents/Info.plist"
	@plutil -replace CFBundleShortVersionString -string "$(VERSION)" "$(RELEASE_BUNDLE)/Contents/Info.plist"
	@plutil -replace CFBundleVersion -string "$(VERSION)" "$(RELEASE_BUNDLE)/Contents/Info.plist"
	@plutil -replace LSMinimumSystemVersion -string "$(MACOS_MIN)" "$(RELEASE_BUNDLE)/Contents/Info.plist"
	@bundle=$$(cd "$(RELEASE_BUNDLE)" && pwd) && cd core && MACOSX_DEPLOYMENT_TARGET=$(MACOS_MIN) go build -trimpath -o "$$bundle/Contents/MacOS/core" ./cmd/core
	@odin build shell $(ODIN_VET) -minimum-os-version:$(MACOS_MIN) -out:"$(RELEASE_BUNDLE)/Contents/MacOS/shell"
	@$(TOOLCHAIN) bundle "$(RELEASE_BUNDLE)/Contents/Resources/toolchain"
	@release/macho.sh "$(RELEASE_BUNDLE)/Contents/Resources/toolchain" | sed -En 's/^(.*): Mach-O .*(executable|dynamically linked shared library).*/\1/p' | while IFS= read -r f; do codesign --force --sign - "$$f" || exit 1; done
	@codesign --force --sign - --identifier $(RELEASE_ID).core "$(RELEASE_BUNDLE)/Contents/MacOS/core"
	@codesign --force --sign - --identifier $(RELEASE_ID) "$(RELEASE_BUNDLE)"

# Packaging alone is not verification; run verify-release on the resulting DMG.
release-dmg: release-bundle
	@case "$(RELEASE_DMG)" in *.dmg) ;; *) echo "RELEASE_DMG must name a .dmg file" >&2; exit 1;; esac
	@release/make-dmg.sh "$(RELEASE_BUNDLE)" "Daddy Menu" "$(RELEASE_DMG)"

# verify-release mounts the DMG and checks the app inside it. It publishes nothing.
verify-release: check-toolchain
	@release/verify.sh "$(RELEASE_DMG)" "$(VERSION)" "$(RELEASE_ID)" "$(MACOS_MIN)"

generate: check-toolchain
	@tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && ( cd core && go run ./cmd/dmgen -o "$$tmp" ) || exit 1; \
	for f in $(GENERATED); do mkdir -p "shell/$$(dirname $$f)" && cp "$$tmp/$$f" "shell/$$f" || exit 1; done

check-codegen: check-toolchain
	@tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && ( cd core && go run ./cmd/dmgen -o "$$tmp" ) || exit 1; \
	rc=0; for f in $(GENERATED); do diff -u "shell/$$f" "$$tmp/$$f" || rc=1; done; exit $$rc
