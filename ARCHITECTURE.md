# Architecture

How daddy-menu realizes [VISION.md](VISION.md) on Odin, Go, and WebAssembly.
Each section states a decision and its reason; tradeoffs and open questions are collected at the end.

## Who owns what

| Part | Language | Owns | Why this language |
| --- | --- | --- | --- |
| Shell | Odin | Tray icon, popover and pinned windows, layout, text, GPU rendering, input, the composer and Keep/Undo bar | No GC and explicit allocators give predictable frame times and a small resident footprint; direct Objective-C and Metal interop without a runtime in between |
| Core | Go | Agent runtime (ACP), change sessions, the file watcher and extension builds, the Wasm runtime for every extension, the shared store, background scheduling, telemetry, update checks | Subprocesses, JSON-RPC over stdio, HTTP, git, and concurrency are what Go's standard library is built for; wazero gives a pure-Go Wasm runtime with no cgo |
| Extensions | Go, compiled by TinyGo to Wasm | Widgets, root layouts, settings sections, server actions, background tasks | Wasm gives each extension its own memory, a host-chosen import list, and interruptible execution; Go is the language the embedded agent writes most reliably, and the SDK types come from the same Go source the core uses |

The shell never runs extension code and never holds a secret.
The core never draws a pixel.
Extensions never reach the filesystem, network, or a process except through host imports the core implements.

## Process model

```
 ┌──────────────────────────── DaddyMenu.app ───────────────────────────┐
 │                                                                      │
 │  ┌──────────────────────┐   unix socket, framed    ┌───────────────┐ │
 │  │ shell (Odin)         │◄────── binary msgs ─────►│ core (Go)     │ │
 │  │ tray, windows        │   view trees down,       │ wazero        │ │
 │  │ layout, Metal paint  │   input events up        │  ├ view.wasm  │ │
 │  │ cached view trees    │                          │  ├ server.wasm│ │
 │  └──────────────────────┘                          │  └ layout.wasm│ │
 │                                                    │ SQLite, git   │ │
 │                                                    └──────┬────────┘ │
 └───────────────────────────────────────────────────────────┼──────────┘
                                    stdio ACP, only during a turn │
                                                  ┌──────────────▼──┐
                                                  │ agent CLI       │
                                                  │ claude/codex/...│
                                                  └─────────────────┘
```

- **Two host processes, one wire.**
  The shell is the login item; it spawns the core as a bundled helper, talks to it over a Unix domain socket with length-prefixed binary frames, and restarts it with a capped backoff if it dies.
  The core exits when the socket closes, so it can never outlive the shell.
  Two processes rather than one Go c-archive linked into the shell, because a crash in extension hosting, agent handling, or a host function must not take the popover with it, and because keeping secrets in a process that never draws is the same boundary baby-menu drew between main and renderer.
- **Shell survives core restarts.**
  The shell keeps the last view tree per widget, so a core restart shows the last real render plus an explicit "core restarting" state, never a blank popover.
- **Agent CLI only during a turn.**
  The core starts the agent subprocess when a turn is accepted and lets it exit when the turn ends; the conversation resumes from the core's session store.
  Built-in agent adapters are Go packages in the core, so no Node runtime ships with the app.
- **All extensions in one core.**
  Every extension module runs as its own wazero module instance inside the core, not as its own process.
  Wasm already gives each instance separate linear memory and a separate import list, so per-process isolation would multiply memory for no extra boundary.

## Extensions

An extension is a directory `<id>/` in the active workspace (`~/.daddy-menu/extensions` packaged, a gitignored dev copy in source mode), holding Go source against the SDK that the host ships into the workspace.

| Module | Built from | Exports | Imports it gets |
| --- | --- | --- | --- |
| `view.wasm` | `<id>/view/` | `render`, `on_event`, `on_message`, optional `render_settings`, `snapshot`/`restore` | `dm_view`: log, clock, `invoke` (async server-action request). Nothing privileged |
| `server.wasm` | `<id>/server/`, optional | named actions, optional `background` | `dm_server`: HTTP, process exec, filesystem read/write, shared store, notifications, log, clock |
| `layout.wasm` | root `layout/`, optional | `render` | same as `dm_view`, plus the active widget list |

- **Two modules per extension, split by privilege.**
  The view/server split that baby-menu enforced by convention is enforced here by the import table: a view module that wants the network has no function to call.
  Only normalized results of server actions cross into a view.
- **One generic invoke, one host ABI.**
  A view reaches server actions only through `invoke(extension, action, input)`, answered asynchronously through `on_message`.
  New capability is a new, versioned entry in `dm_server` or `dm_view`, never a function for one widget.
  Libraries an extension wants are compiled into its own module, so reach beyond the SDK never grows a host allowlist.
- **WASI, minimally.**
  Modules target TinyGo's `wasip1` so the Go standard library works, but the core configures WASI with no preopened directories and no sockets; only clock, random, and stdout/stderr (routed to the extension log) are live.
- **Contracts have one source.**
  The host ABI, the view tree encoding, and the SDK types are defined once in the core's Go `sdk/abi` package.
  A generator emits the Odin decoder for the shell; the generated file is tracked and CI fails when it is stale, as baby-menu does for `@babymenu/contracts`.
  Every module records the ABI version it was built against, and the core refuses to instantiate a module from an unknown major version with a truthful error.
- **Module lifetime.**
  An unchanged module instance stays alive across renders, invokes, and background ticks, so module-scope values remain an ephemeral cache that resets on code edits and restarts.

## Build and load

1. The core watches the workspace (FSEvents through the Go watcher), debounces, and maps changed files to the affected modules.
2. It runs the bundled, pinned TinyGo against the changed module with `-no-debug`, writing output content-addressed by source hash under `~/.daddy-menu/cache/modules/`.
3. wazero compiles the Wasm to native code ahead of instantiation, with a compilation cache on disk under `~/.daddy-menu/cache/wasm/`, so a restart does not recompile unchanged modules.
4. The core instantiates the new module beside the old one, calls `restore` with the old instance's `snapshot` when both declare the same state schema hash, then swaps atomically and closes the old instance.
5. A build or instantiate failure leaves the old instance serving and attaches the sanitized compiler error to that widget's card; a root layout that fails falls back to the built-in column, and the reason is visible, not just logged.

Change sessions, Keep/Undo, seeding of managed defaults, recipes, and the agent prompt behave exactly as the vision states and as baby-menu implements them; only the language they are written in moves to Go.

## Rendering

The rendering decision that matters most: **extension code produces a view tree, the shell draws it, and no extension code runs per frame.**

- **View tree.**
  `render` returns a flat, versioned binary encoding of nodes (box, row, column, grid, text, image, path, and the host component kit: card, badge, progress, table, button, select, field) with stable keys and per-node content hashes.
  The SDK builds it in linear memory; the core copies the bytes out once and forwards them unchanged.
  A tree identical to the last one sent (same root hash) is not sent at all.
- **The component kit lives in the shell.**
  Design tokens, text styles, and components are drawn by Odin from one token source, so every widget matches the host and none ships its own styling engine.
  This is the counterpart of `@babymenu/ui`: a deliberate, tested public surface.
- **Root layout composes by reference.**
  A layout's tree places widgets with `slot(id)` nodes; the shell splices each widget's tree into its slot, so a widget update never re-runs the layout module.
- **Retained, damage-tracked, on-demand painting.**
  The shell keeps a retained tree per widget, diffs incoming trees by key and hash, re-lays out only dirty subtrees, and repaints only damaged regions through Metal.
  It requests frames from the display link only while something is dirty or a host-owned transition is running, and it draws nothing while no window is visible.
- **Text.**
  Shaping and fallback go through Core Text; rasterized glyphs live in a shared atlas that survives popover close, so reopening never re-rasterizes.
- **Animation is host-owned.**
  Transitions (value tweens, appear/disappear) are declared on nodes and run in the shell, so smooth motion never requires calling into Wasm per frame.
- **Input.**
  The shell hit-tests against its retained tree and sends `(widget, handler id, payload)` to the core, which calls `on_event` and returns the next tree.
  Text fields, focus, and IME are owned by the shell; the extension receives committed values.
- **Pinned widgets** are additional shell windows rendering the same retained tree, so pinning costs a window, not a second render.

## Data flow

- **Opening the popover.**
  The shell shows the window and paints every widget from its retained trees in the first frame, with no round trip.
  It then reports visibility; the core runs `refreshView` for visible refreshable widgets, and new trees replace old ones in place as they arrive.
- **Background update.**
  A `background` tick writes to the shared store and posts an update; the core re-renders affected views even while the popover is hidden (a render is cheap and keeps the cached frame truthful), but the shell paints nothing until a window is visible.
- **Agent turn.**
  Composer text goes to the core; the core rejects an overlapping turn, opens a change session, runs the agent, rebuilds changed modules as files land, and on turn end derives Keep/Undo from the actual diff and sends it to the shell.

## Budgets

These are the targets the design is built to meet.
They are measured on the packaged app on Apple silicon, held by an automated budget test against the packaged build, and treated as regressions when exceeded.
The first implementation spike either confirms each number or revises it in this file with the measurement that justified the change.

| Metric | Target | Basis |
| --- | --- | --- |
| Idle CPU, popover closed, no background task due | < 0.1% of one core averaged over 10 min | No render loop, no polling; the shell sleeps on the run loop and the Go scheduler parks when no goroutine is runnable |
| Host wakeups while idle | at most one per coalesced background tick | All background tasks align to one shared timer grid with the 60-second minimum from baby-menu, so ten extensions wake the machine once a minute, not ten times |
| Resident memory, shell + core, 10 typical widgets | ≤ 60 MB closed, ≤ 80 MB open | A native Metal shell with no browser engine, one Go runtime, and TinyGo modules of a few hundred KB each |
| Per-instance linear memory | 16 MiB cap by default | Enforced by wazero's memory page limit; an instance that hits it traps and its widget shows the failure |
| Tray click to complete first frame | ≤ 16 ms p95 | Retained trees and a warm atlas mean the first frame needs no core round trip |
| View tree received to pixels, 10-widget popover | ≤ 4 ms p95 | Key/hash diffing touches only changed nodes; layout and paint are proportional to damage |
| `render` per call | soft 2 ms (reported as slow), hard 50 ms (interrupted) | wazero closes the instance on context deadline; the widget shows a "stopped responding" state and the next update re-instantiates it |
| Input to updated pixels | ≤ 16 ms p95 | One socket round trip plus one `on_event` and `render` call |
| Save to updated widget | ≤ 3 s p50 | TinyGo build time dominates; wazero compile and swap are milliseconds |

The core and shell each expose counters (RSS, wakeups, render and paint timings per widget) to a development-only stats view and to the budget test, so every number above is read from the product rather than estimated.

## Security boundaries

- The shell holds no credentials, runs no extension code, and parses only view trees, which are data with no scripting.
- View modules have no privileged imports; their only route outward is `invoke`, answered with server-action results.
- Server modules hold secrets in their own linear memory and the core; failure text crossing to the shell is sanitized by the core first.
- Packaged runtime state lives under `~/.daddy-menu`: extensions, the SQLite store, module and compilation caches, preferences, logs, snapshots, and agent sessions.
  None of it is written into the app bundle, which holds only the shell, the core, and the pinned TinyGo toolchain.

## Repository layout

| Path | What lives here |
| --- | --- |
| `shell/` | Odin shell: platform layer (AppKit through Objective-C interop), renderer, layout, component kit, generated ABI decoder |
| `core/` | Go core: agent runtime and adapters, change sessions, builder, wazero host, store, scheduler, socket server |
| `sdk/` | Go SDK shipped into each workspace; `sdk/abi` is the single contract source |
| `extensions/` | Shipped managed defaults (starter widget), recipes, and the workspace `AGENTS.md` |
| `tests/` | Unit, end-to-end, and packaged-app budget tests |

## Tradeoffs

- **The shell rebuilds what a browser gave baby-menu for free.**
  Text input with IME, accessibility through `NSAccessibility`, and the component kit are now ours to write and test.
  This is the price of the resource and rendering principles, and it is paid in the shell once rather than by every widget.
- **Extensions cannot draw arbitrary pixels.**
  A widget is limited to the node set and the kit; a new visual primitive is a host change.
  That keeps extension code off the frame path and every widget on the design system, at the cost of expressiveness.
- **TinyGo is a subset of Go.**
  Some reflection-heavy and OS-dependent standard library packages do not work, and the toolchain adds tens of megabytes to the app bundle.
  It is chosen over standard Go's `wasip1` output because standard Go modules are megabytes each with a much larger minimum heap, which breaks the memory budget at ten widgets.
- **Starting the agent per turn costs latency.**
  A cold agent CLI adds startup time to every turn in exchange for zero idle cost between turns.
- **One core process is one failure domain for extension hosting.**
  A bug in wazero or a host function restarts the core and every extension with it; the shell's retained trees keep the popover truthful while it does.

## Open questions

- **TinyGo coverage for real recipes.**
  The bundled quota recipes need JSON, HTTP through `dm_server`, and token handling; a spike porting them decides whether any gap needs an SDK helper.
- **Odin as a second extension language.**
  Odin compiles to Wasm with no GC and smaller modules; it stays out until the agent's Odin output quality is proven by the same recipe spike.
- **Other hosts.**
  The renderer backend is Metal only; its interface is kept to quads, glyphs, paths, and images so a Windows or Linux host can add its own backend, but none is designed yet.
- **Per-extension capability grants.**
  Every server module currently gets the full `dm_server` set, matching baby-menu's server actions; the import table makes narrower grants possible without an ABI break if they are ever wanted.
- **Hot-reload state.**
  `snapshot`/`restore` preserves view state only across schema-compatible edits; whether that matches what Fast Refresh gave baby-menu well enough is decided by use.
