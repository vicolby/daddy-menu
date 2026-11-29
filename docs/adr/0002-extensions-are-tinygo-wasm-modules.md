# Extensions are Go compiled by TinyGo to WebAssembly

Extensions are Go source in the extension workspace that the host builds with a pinned TinyGo into WebAssembly modules, rather than JavaScript in a browser engine, a script VM per widget, or native plugins.
Wasm gives each extension its own memory, an import list the host chooses, and execution the host can interrupt; Go is the language the embedded agent writes most reliably, and the SDK types come from the same Go source the core uses.

## Considered Options

- Standard Go `wasip1` output: rejected because each module is megabytes with a much larger minimum heap, which breaks the memory budget at ten widgets.
- Odin as an extension language: kept out until the embedded agent's Odin output is proven.

## Consequences

TinyGo is a subset of Go, so some reflection-heavy and OS-dependent standard library packages do not work.
TinyGo needs a full Go toolchain to build.
v1 builds with the developer's TinyGo, a Go version that TinyGo supports, and Binaryen's `wasm-opt`. The builder searches `PATH` first, then standard Homebrew and Go install directories, so an app launched from Finder or the Dock can find the tools without the shell's `PATH`. The fallback directories, TinyGo pin, and supported Go range are defined in [`core/builder/toolchain.go`](../../core/builder/toolchain.go). A missing tool produces a short error naming the tool and its Homebrew install command; an unsupported toolchain produces an error naming the version requirements.
Bundling these toolchains into the app is a packaging decision deferred past v1, kept as an [open question in `ARCHITECTURE.md`](../../ARCHITECTURE.md#open-questions).
