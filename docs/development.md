# Development setup

## Toolchain

Local machines, the `no-mistakes` pipeline, and CI build with the same pinned toolchain: Go, staticcheck, Odin, TinyGo, Binaryen, and ShellCheck on macOS arm64.
[`toolchain/pins.txt`](../toolchain/pins.txt) holds the version, archive URL, and sha256 that `make setup` and CI install, and CI reads it through the same script you run.

```sh
make setup
```

`make setup` downloads each archive, checks its sha256, and installs it under `~/.local/share/daddy-menu/toolchain`.
It records the verified sha and installs again when that sha differs or an executable is missing; an install that still matches is left in place.
It writes nothing outside that directory.
After it runs, the installed tools need no network, so an offline agent can use them.
Run it again after a pin changes.

`make` puts the toolchain's `bin/` first on `PATH` for its own commands, so the pinned tools run even when another Odin or Go is installed, and your shell `PATH` is untouched.
To run a tool by hand, put `$(toolchain/toolchain.sh bin)` first on `PATH`.

Every `make` target except `setup` runs `toolchain/toolchain.sh check` first.
It fails with the tool, the pinned version, what it found, and the setup command when a pinned executable is missing or the tool first on `PATH` is not the pinned one, so a wrong compiler never runs quietly.
Odin reports a nightly name and commit rather than its release tag, so `pins.txt` records that text for the check.

To bump a tool, change its row in `toolchain/pins.txt` with the new version, the text its version command prints, the release asset's sha256, and the URL.

Go modules are fetched by `go` into the usual module cache, which an offline machine must already hold.

## Running the suite in parts

`make test` runs the Go and Odin suites locally. Run `make test-race` as well for Go race-detector coverage.
To run selected packages from the tests module, use `make test-pkgs PKGS="e2e registry"`. `make test-rest` runs the other Go packages and all Odin tests, excluding the tests-module packages named by `SLOW_TEST_PKGS` in the [`Makefile`](../Makefile). `make test-race RACE_PKGS=./registry/...` selects a subset of the race-detector run.
CI partitions these suites across separate runners because the slow packages each use most of a runner's CPU. [`.github/workflows/ci.yml`](../.github/workflows/ci.yml) defines the job assignments and aggregate check.
A package added to `SLOW_TEST_PKGS` or `RACE_PKGS` needs a matching CI selection; `tests/makefile` checks that the partitions preserve coverage.

## Embedded agent setup

Running turns in the app requires an installed Claude Code CLI, separate from the build toolchain.
Run `claude` in a terminal to sign in before submitting a request in the composer.
The CLI must be on your login shell's `PATH`; a missing CLI or rejected credentials produces an actionable turn failure.
The adapter keeps the CLI's sessions and configuration file in `agents/claude` under the state directory (`~/.daddy-menu`, or the checkout's gitignored `.daddy-menu` for a source build) and reuses the login that `claude` stored in the keychain, so there is no second sign-in.
The CLI finds that login through `CLAUDE_SECURESTORAGE_CONFIG_DIR`, a variable the CLI does not document (it was read from CLI 2.1.323 and confirmed against it), so a CLI release can change it.
If turns start reporting that Claude Code is not signed in after a CLI update, `claude auth status` in a terminal tells whether the login itself is intact, and the adapter's tests in `tests/agent/claude` show the contract it relies on.
To check state placement and login against your own account, run a turn from the app, then look for `agents/claude/projects/*/*.jsonl` under the state directory; `~/.claude/projects` gains no new entry for the extension workspace.
`DADDY_MENU_TEST_CLAUDE=$(command -v claude) make test` also runs the real-CLI tests, which use a local stand-in provider and no account.
`DADDY_MENU_TEST_LIVE_AGENT=1 go test ./e2e -run TestARealAgent -timeout 25m` in `tests` runs the live check against the signed-in CLI and spends real model usage: it asks for a widget backed by a server action, waits for it to build and show the server's answer, then Undoes it.
Run it after any change to the guidance, and fix the guidance wherever the wording appears when a widget lands wrong.
See the [Claude adapter](../core/agent/claude/claude.go) for workspace configuration isolation and session recovery, and the [turn runner](../core/turn/turn.go) for session lifetime.

## Tests that need a GPU session

The `tests/metal` tests render offscreen with Metal and compare against the [reference images](../tests/metal/testdata), so they need a Metal device.
That means a logged-in macOS GUI session on a machine with a GPU.
A headless or sandboxed process, a plain SSH session without a GUI login, or a VM without a GPU cannot create a device, and the tests fail with "no Metal device, or the shaders do not build" instead of skipping.
Run them from a terminal in the GUI session, or through a launch agent in the user's GUI domain.
A failure there is an environment gap to fix, not a result to skip: everything that can run live runs live.

`PATH="$(toolchain/toolchain.sh bin):$PATH" DM_UPDATE_REFERENCES=1 odin test tests/metal` rewrites the reference images; a visual change ships with the new images.

## Native UI tests

The native UI tests in `tests/e2e` run the dev app bundle on the real menu bar and display: they click the tray button, move the real pointer to click inside the popover, type into the composer, and capture the popover window.
They are the only tests of real click routing, so run them after a change to the platform layer, the popover, layout, or hit testing.
The live tests skip unless `DM_NATIVE_UI_TEST=1` is set, and `make test` and CI leave it unset.
`TestNativeComposerReturnKeys` and `TestPlatformWindowLifecycle` also open real windows, but run without the opt-in and remain part of `make test` and CI. They take the same desktop lock as the opt-in tests.

They need:

- A logged-in macOS GUI session with the desktop unlocked and the display awake, as for the Metal tests above.
- The pinned toolchain from `make setup`, and `swift` from the Xcode Command Line Tools, which runs the drivers in `tests/e2e/testdata`.
- Accessibility access for the terminal or app that runs `go test`, which also allows posting mouse and keyboard events, in System Settings > Privacy & Security > Accessibility.
- Screen Recording access for the same app, in System Settings > Privacy & Security > Screen Recording. The tests capture the popover as evidence, and `TestLiveClickPressesAKitButton` finds the button it clicks in a capture.
- Hands off the mouse and keyboard while they run.

From `tests`:

```sh
mkdir -p evidence
PATH="$(../toolchain/toolchain.sh bin):$PATH" DM_NATIVE_UI_TEST=1 DM_LIVE_EVIDENCE=$PWD/evidence \
  go test ./e2e -run 'TestNative|TestLive|TestImageNativePopoverEvidence' -timeout 30m -v
```

Narrow `-run` to one test, such as `TestLiveClickPressesAKitButton`, to run just that one.
`DM_LIVE_EVIDENCE` names an existing directory that keeps the screenshots and logs. Some capture tests require it; others default to a temporary directory that is removed after the test.
The native tests share one menu bar, pointer, and active popover, so within one `go test` process they take turns, while the headless tests keep running in parallel. A full run takes several minutes, hence the longer timeout.
The lock only covers one process: never run native UI tests from two checkouts or two `go test` processes at once on the same machine, because their popovers close each other and their clicks land in the wrong window.
A failure from a missing permission or a locked screen is an environment gap to fix, not a reason to skip the test.

## Packaged-app budget test

`make test-budget` holds the memory and idle wakeup rows of the Budgets table in [`ARCHITECTURE.md`](../ARCHITECTURE.md) to the packaged app.
It builds the release bundle, gives its copy the bundle identifier `com.github.vicolby.daddy-menu.budget-test` and an ad hoc signature, and launches that copy with a private `HOME`, `TMPDIR` and `PATH` and ten static view-only widgets (`tests/budget/testdata/widgets`).
It never touches the installed app, its preferences, your workspace or the network, and runs no turn, so it needs no credentials.
It then opens, scrolls and closes the real popover and reads the shell's and the core's `phys_footprint` and wakeups from the kernel at fixed points; [`tests/budget/doc.go`](../tests/budget/doc.go) lists them.
Both launches must show all ten fixture titles in screenshots along the widget column, checked with Vision text recognition, and registry failures reject the workload.
A run takes about five minutes, most of it waiting at those points, and prints every sample, so a change that moves memory without breaking a budget still shows.

It has the requirements of the native UI tests above, because it drives the same tray button and popover with the same Swift driver: a logged-in macOS GUI session with the desktop unlocked, Accessibility and Screen Recording access for the terminal that runs it, and hands off the mouse.
CI runs no job that has them, and the existing native UI tests are left out of CI for the same reason, so `make test` and CI skip the test, with a message, unless `DM_NATIVE_UI_TEST=1` is set. `make test-budget` sets it.
A CI job could run `make test-budget` once a runner is known to grant those permissions; nothing in the test needs more.
Like the native UI tests it takes the one desktop: run it on an idle machine, not beside another native UI run.
`DM_LIVE_EVIDENCE` names a directory that keeps the popover screenshots the run takes.

The idle wakeup check holds the shell to a few wakeups over 60 seconds with the popover closed and nothing due. The core's count is logged beside it and not held, because the Go runtime wakes the core in bursts after activity. The check is known to fail today: the packaged shell wakes about 21 times a minute with the popover closed, because of the state `metal.init` creates ([#152](https://github.com/vicolby/daddy-menu/issues/152)).
The check is not skipped. It measures on every run and logs the violation as `KNOWN FAILING`, and the run passes.
When the shell is fixed the run fails and says so, until `wakeupsKnownFailing` in [`tests/budget/checks_test.go`](../tests/budget/checks_test.go) is set to `false`, which enforces the check from then on.

## Releasing

A release is the ad-hoc signed, arm64, unnotarized app in a DMG, published to GitHub releases and to the `vicolby/homebrew-tap` cask.
Install it with `brew install --cask vicolby/tap/daddy-menu`. No separate build toolchain installation is needed; bundling, tool lookup, and supported versions follow the [toolchain policy](adr/0002-extensions-are-tinygo-wasm-modules.md). The cask declares the `claude-code` cask, whose CLI the agent adapter runs, and its caveats tell the user to sign in with `claude`, since a login cannot be a dependency. `git` is not declared because the macOS Command Line Tools provide it. [`core/runtimedeps`](../core/runtimedeps/runtimedeps.go) lists the required non-system programs and whether the bundle or the cask supplies each; `tests/release` fails if the cask omits a Homebrew dependency or the bundle omits a bundled tool, so add a new required program there. The cask attempts to remove quarantine from the installed app because it is not notarized; this bypasses Gatekeeper's quarantine check.
`make release-dmg VERSION=0.0.1` builds `build/Daddy Menu.app` and `build/Daddy-Menu-0.0.1-arm64.dmg`, and `make verify-release VERSION=0.0.1` mounts the DMG, checks the identity, version, macOS floor, architecture, and ad-hoc signature (including every bundled executable), runs the bundled `go version`, `tinygo version`, and `wasm-opt --version` from the mounted DMG and builds a module with them, confirms the shell and core carry no dev build, and launches the packaged app until it connects to its core.
Neither publishes anything. `tests/release` runs both on every pull request, along with the cask and tap update.
Packaging uses [`release/make-dmg.sh`](../release/make-dmg.sh) to retry failed image creation within a fixed budget, preserving `hdiutil` failure diagnostics and limiting scratch-image cleanup to the invocation's private temporary directory.
Verification retries a busy detach before forcing it, including when the image's contents fail verification.
`MACOS_MIN` in the `Makefile` is the macOS floor of the Mach-O files, `LSMinimumSystemVersion`, and the cask's `depends_on macos:` floor.

Manually dispatch the `Release` workflow in [`.github/workflows/release.yml`](../.github/workflows/release.yml), select `main`, and supply a version such as `0.0.1` without a leading `v`. It needs the `HOMEBREW_TAP_TOKEN` repository secret with push access to `vicolby/homebrew-tap`.
For an unpublished version, any existing `v<version>` tag must resolve to the dispatched commit, and any existing draft must target that exact commit SHA; a mismatch stops publication.
The workflow validates the checkout, builds and verifies the DMG, publishes the GitHub release, checks the published asset's sha256, and writes `Casks/daddy-menu.rb` into the tap.
Rerunning a published version downloads its existing DMG and updates the tap without rebuilding or replacing the release asset.
