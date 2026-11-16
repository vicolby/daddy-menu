# Development setup

## Toolchain

Local machines, the `no-mistakes` pipeline, and CI build with the same pinned toolchain: Go, staticcheck, Odin, TinyGo, and Binaryen on macOS arm64.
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

## Embedded agent setup

Running turns in the app requires an installed Claude Code CLI, separate from the build toolchain.
Run `claude` in a terminal to sign in before submitting a request in the composer.
The CLI must be on your login shell's `PATH`; a missing CLI or rejected credentials produces an actionable turn failure.
See [the agent process model](../ARCHITECTURE.md#process-model) for workspace configuration isolation and session handling.

## Tests that need a GPU session

The `tests/metal` tests render offscreen with Metal and compare against the [reference images](../tests/metal/testdata), so they need a Metal device.
That means a logged-in macOS GUI session on a machine with a GPU.
A headless or sandboxed process, a plain SSH session without a GUI login, or a VM without a GPU cannot create a device, and the tests fail with "no Metal device, or the shaders do not build" instead of skipping.
Run them from a terminal in the GUI session, or through a launch agent in the user's GUI domain.
A failure there is an environment gap to fix, not a result to skip: everything that can run live runs live.

`PATH="$(toolchain/toolchain.sh bin):$PATH" DM_UPDATE_REFERENCES=1 odin test tests/metal` rewrites the reference images; a visual change ships with the new images.
