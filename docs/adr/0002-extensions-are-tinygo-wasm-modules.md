# Extensions are Go compiled by TinyGo to WebAssembly

Extensions are Go source in the extension workspace that the host builds with a pinned TinyGo into WebAssembly modules, rather than JavaScript in a browser engine, a script VM per widget, or native plugins.
Wasm gives each extension its own memory, an import list the host chooses, and execution the host can interrupt; Go is the language the embedded agent writes most reliably, and the SDK types come from the same Go source the core uses.

## Considered Options

- Standard Go `wasip1` output: rejected because each module is megabytes with a much larger minimum heap, which breaks the memory budget at ten widgets.
- Odin as an extension language: kept out until the embedded agent's Odin output is proven.

## Consequences

TinyGo is a subset of Go, so some reflection-heavy and OS-dependent standard library packages do not work.
TinyGo needs a full Go toolchain to build.
The release app bundle carries its build toolchain in `Contents/Resources/toolchain`: the pinned TinyGo with its LLVM and wasi-libc, the pinned Go that TinyGo supports, and Binaryen's `wasm-opt`, arm64 only. [`toolchain/pins.txt`](../../toolchain/pins.txt) pins each by exact version and sha256, and `toolchain/toolchain.sh bundle` copies them, trimmed to what a wasip1 module build reads, so CI and a person build the same bundle. The bundle is read-only at run time; the builder keeps its caches under the state directory.
The builder resolves each tool in the bundle first, then on `PATH`, then in the standard Homebrew and Go install directories, so a source checkout builds with the developer's tools. The TinyGo pin, supported Go range, and fallback directories are defined in [`core/builder/toolchain.go`](../../core/builder/toolchain.go). A tool that is missing from every place produces a short error naming it and what to do (reinstall the app, or the Homebrew command in a source checkout); a bundled tool that is present but broken is reported rather than replaced by one on `PATH`.
This replaces the earlier v1 policy of using the developer's TinyGo, Go, and `wasm-opt`: an app opened from Finder or the Dock gets a minimal `PATH`, and a user should not have to install a toolchain, or the TinyGo Homebrew tap, for the app's first widget to build. The cost is a larger download and disk footprint, described under [`ARCHITECTURE.md`](../../ARCHITECTURE.md#tradeoffs).
