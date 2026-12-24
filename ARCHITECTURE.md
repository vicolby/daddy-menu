# Architecture

How daddy-menu realizes [VISION.md](VISION.md) on Odin, Go, and WebAssembly.
Each section states a decision and its reason, plus the invariants that hold it in place.
Behavior lives in the package documentation each section links to, so a change to behavior edits the package and not this file.
Tradeoffs and open questions are collected at the end.

## Who owns what

| Part | Language | Owns | Why this language |
| --- | --- | --- | --- |
| Shell | Odin | Tray icon, popover and pinned windows, layout, text, GPU rendering, input, the composer and Keep/Undo bar | No GC and explicit allocators give predictable frame times and a small resident footprint; direct Objective-C and Metal interop without a runtime in between |
| Core | Go | Agent runtime (ACP), change sessions, the file watcher and extension builds, the Wasm runtime for every extension, background scheduling, telemetry, update checks | Subprocesses, JSON-RPC over stdio, HTTP, git, and concurrency are what Go's standard library is built for; wazero gives a pure-Go Wasm runtime with no cgo |
| Extensions | Go, compiled by TinyGo to Wasm | Widgets, root layouts, settings sections, server actions, background tasks | Wasm gives each extension its own memory, a host-chosen import list, and interruptible execution; Go is the language the embedded agent writes most reliably, and the SDK types come from the same Go source the core uses |

The shell never runs extension code and never holds a secret.
The core never draws a pixel.
Extensions never reach the filesystem, network, or a process except through host functions the core implements.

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
 │                                                    │ git           │ │
 │                                                    └──────┬────────┘ │
 └───────────────────────────────────────────────────────────┼──────────┘
                                    stdio via adapter, per turn   │
                                                  ┌──────────────▼──┐
                                                  │ agent CLI       │
                                                  │ claude/codex/...│
                                                  └─────────────────┘
```

- **Two host processes, one wire.**
  The shell is the login item in packaged releases; it spawns the core as a bundled helper and talks to it over a Unix domain socket with length-prefixed binary frames.
  Two processes rather than one Go c-archive linked into the shell, because a crash in extension hosting, agent handling, or a host function must not take the popover with it.
  Keeping secrets in a process that never draws is the same boundary baby-menu drew between main and renderer.
  The shell's [supervisor](shell/supervisor/supervisor.odin) documents spawning, restart backoff, the hello exchange, protocol-version refusal, and quitting.
  The [platform layer](shell/platform/platform.odin) owns the status item's context menu and accessibility Show Menu action;
  [keyboard translation](shell/platform/keyboard.odin) keeps popover command shortcuts reachable with non-Latin input layouts.
  The development bundle follows the separate identity and launch restrictions documented by `BUNDLE` in the [`Makefile`](Makefile).
- **The core cannot outlive the shell.**
  The core exits when the socket closes, and it also watches an inherited stdin pipe whose EOF ends it before the shell connects.
  Quit never strands a core, and it never discards undecided changes: while a turn runs or changes await Keep or Undo, Quit asks the user to resolve them first.
- **The shell survives core restarts and stays truthful.**
  The shell keeps the last view tree per widget for its own lifetime, so a core restart shows the last real render plus an explicit "Core restarting" or "Core is down" banner, never a blank popover.
  A reconnect is a fresh launch render with no replay protocol, and the banner clears once every listed widget has delivered a launch result.
  In every down case the shell stays running, so the popover can say how to recover.
- **Agent CLI only during a turn.**
  The core starts the agent subprocess when a turn is accepted and reaps it before reporting the result, so nothing agent-shaped is resident between turns.
  The agent seam is `core/agent`: a prompt in, a stream of updates out, then one end with a stop reason.
  Each built-in adapter is a Go package that translates its CLI's own protocol to that seam, so no Node runtime ships and a native ACP adapter can be added without changing the turn runner.
  The [Claude Code adapter](core/agent/claude/claude.go) documents its process flags, settings isolation, state directory, sign-in handling, typed failures, and cancellation.
  The scripted [fake adapter](core/agent/fake/fake.go) is reachable only in a `devtrigger` build; a release build ignores `DM_FAKE_AGENT`.
- **Agent guidance is scoped to the workspace and SDK.**
  [`core/guidance`](core/guidance/guidance.go) documents the allowed references, prompt assembly, and the workspace instructions seeded from [`extensions/AGENTS.md`](extensions/AGENTS.md).
  [`tests/guidance`](tests/guidance) checks those references, provider neutrality, and SDK entry point coverage.
- **Agent failures and progress carry nothing raw.**
  Failure text is written by the adapter and tool progress uses fixed summaries, so no provider payload, credential, or tool argument reaches the shell.
  The core reads, copies, and writes no credential for the agent, and puts none on a command line.
- **All extensions in one core.**
  Every extension module runs as its own wazero module instance inside the core, not as its own process.
  Wasm already gives each instance separate linear memory and a separate import list, so per-process isolation would multiply memory for no extra boundary.

## Extensions

An extension is a directory `<id>/` in the active workspace (`~/.daddy-menu/extensions` packaged, `<checkout>/.daddy-menu/extensions` in source mode, gitignored), holding Go source against the SDK, whose source the host keeps in the state directory beside the workspace (`~/.daddy-menu/sdk` packaged, `<checkout>/.daddy-menu/sdk` in source mode).
The core restores that directory from the SDK embedded in its binary on every launch, and the agent reads it there.
An extension's `go.mod` replaces the SDK module with that directory; the [builder's `WithSDK` contract](core/builder/builder.go) defines SDK selection and the vendoring exception.
At each core start, the [seeder](core/seed/seed.go) restores the [managed workspace instructions](core/seed/defaults.go) and runs the [legacy migration](core/seed/migrate.go) before the shell connects.

The module table below is the target contract.
The current [extension host](core/exthost/host.go) loads view and server modules with the import tables in [`sdk/abi/host.go`](sdk/abi/host.go); the layout kind, `background`, `snapshot`/`restore`, and the shared store remain planned.

| Module | Built from | Exports | Imports it gets |
| --- | --- | --- | --- |
| `view.wasm` | `<id>/view/` | `render` (pure), `on_event` (user input and the host's `shown` lifecycle event), `on_message`, optional `render_settings`, `snapshot`/`restore` | `dm_view`. Nothing privileged |
| `server.wasm` | `<id>/server/`, optional | `action` dispatches named actions; optional `background` | `dm_server`, including HTTP, process exec, and filesystem read/write, bounded by [Extension limits](#extension-limits) |
| `layout.wasm` | root `layout/`, optional | `render` | log, clock, the active widget list |

- **Two modules per extension, split by privilege.**
  The view/server split that baby-menu enforced by convention is enforced here by the import table: a view module that wants the network has no function to call.
  Only normalized results of server actions cross into a view.
- **One generic invoke, one host ABI.**
  A view reaches server actions only through `invoke(extension, action, input)`, answered asynchronously through `on_message`.
  `invoke` is callable only from `on_event`; a call from any other export traps like any other guest fault and is handled as a cut-off.
  New capability is a new, versioned entry in `dm_server` or `dm_view`, never a function for one widget.
  Libraries an extension wants are compiled into its own module, so reach beyond the SDK never grows a host allowlist.
- **Views render purely and fetch on `shown`.**
  `render` is a pure function of view state and never calls `invoke`; server data enters a view only through `on_message`, and every `on_event` and `on_message` is followed by a `render`.
  The host delivers `shown` through `on_event` when a view first appears, when the popover opens, and after a build swap; the occasions are listed in [`sdk/abi/event.go`](sdk/abi/event.go).
  Because `render` and `on_message` cannot `invoke`, a server result can never start another fetch, so a view cannot loop.
- **WASI, minimally.**
  Modules target TinyGo's `wasip1` so the Go standard library works, but the core configures WASI with no preopened directories and no sockets; only clock, random, and stdout/stderr (routed to the extension log) are live.
  The SDK sets `time.Local` from the host's time zone ([`core/exthost/zone.go`](core/exthost/zone.go)), so displayed times follow the user's clock.
- **Contracts have one source.**
  The host ABI, the view tree encoding, and the SDK types are defined once in the Go `sdk/abi` package.
  A generator emits the shell's codecs; the generated files are tracked and CI fails when they are stale.
  The wire envelope is host-internal and is defined once in the core [wire schema](core/wire/schema.go), not in `sdk/abi`.
  Every module records the ABI version it was built against through the [SDK marker contract](sdk/abi/marker.go), and the core refuses to instantiate a module from an unknown major version with a truthful error.
  Modules are reactors (`-buildmode=c-shared`), and the extension host documents their entry-point signature and memory protocol.
- **Module lifetime.**
  An unchanged module instance stays alive across renders and invokes, so module-scope values are an ephemeral cache.
  A server is built and instantiated on its first invoke and retained across registry syncs; removal and registry shutdown close both instances.

## Build and load

The core watches the workspace and swaps a rebuilt module in without restarting.
The [watcher](core/watcher/watcher.go) documents which paths map to which modules, and the [builder](core/builder) documents the captured build inputs, the content-addressed cache, and path sanitizing through the [shared sanitizer](core/sanitize/sanitize.go).
The [registry's Swap contract](core/registry/swap.go) documents the swap itself.

- **Build only what changed, once.**
  A burst of writes is one batch, so one build per module, and a content-addressed cache hit skips compilation.
  Cache entries are written atomically, so an interrupted write cannot publish a partial entry.
  Modules are built with `-target=wasip1 -buildmode=c-shared -no-debug` using the [toolchain policy](docs/adr/0002-extensions-are-tinygo-wasm-modules.md).
  wazero compiles ahead of instantiation with an on-disk compilation cache, so a restart recompiles nothing unchanged.
- **Swap atomically; a failure keeps the old instance serving.**
  The core instantiates the new module beside the old one and swaps.
  Every new instance starts with fresh state.
  A build or instantiate failure leaves the old instance serving and attaches the sanitized error to that widget's card, beneath the old content.
  A replacement view's first render must succeed before it replaces a serving view.
  With no instance to keep serving, as at launch or for a new widget, the core sends an error card, its own widget tree, carrying the error.
  An in-flight server action finishes on the instance it started on.
- **A cut-off is not an error card.**
  A cut-off sends `widget_stopped`, and the shell shows the stopped-responding host state.
  The sanitized reason is logged, never placed on the card.
- **Mid-turn build failures are not news.**
  Between the turn runner's `BeginTurn` and `EndTurn`, the agent may still be writing the widget, so build failures are hidden behind a neutral "Building..." line and raw toolchain text never reaches the popover.
  When the agent exits, before the result is sent, the core rebuilds every module built or swapped during the turn, plus those in the change session diff, from disk.
  A build that still fails is shown as "Couldn't build this widget yet" with a "Show details" button the core handles itself, which opens the sanitized detail.
  The rebuild survives Turn Stop and is canceled only when the core disconnects.
  [`core/registry/swap.go`](core/registry/swap.go) documents the retirement of transient results and the cases around them.
- **Turns wait for the launch render.**
  A turn does not edit the workspace until the launch render is done; Stop cancels that wait without starting the agent.
- **Source is not trusted to be well-formed.**
  Symlinks in captured build trees are rejected, absolute local replacement targets are unsupported except for the SDK, which comes from the builder's own SDK directory, and Go workspace mode and user Go configuration are disabled so they cannot redirect compiler inputs.
- **Change sessions are git repositories the host owns.**
  The [git adapter](core/changesession/gitrepo/gitrepo.go) implements the [`Adapter` and `Session` interfaces](core/changesession/changesession.go) with one git repository per recorded workspace folder, a `.git` inside the folder, run with no user git configuration; [ADR-0006](docs/adr/0006-change-sessions-are-git-repositories-per-folder.md) records why, and what git cannot restore.

## Rendering

The rendering decision that matters most: **extension code produces a view tree, the shell draws it, and no extension code runs per frame.**

- **View tree.**
  `render` returns a flat, versioned binary encoding of nodes with stable keys and per-node content hashes.
  The encoding, node kinds, hash inputs, and decoder-enforced validity rules are defined in [`sdk/abi/view_tree.go`](sdk/abi/view_tree.go).
  The core copies the bytes out once and forwards them; a tree identical to the last one sent (same root hash) is not sent, except a widget's next tree after a cut-off.
- **The component kit lives in the shell.**
  Design tokens come from [`shell/tokens`](shell/tokens/tokens.odin) and components are drawn by Odin, so every widget matches the host and none ships its own styling engine.
  [`shell/kit`](shell/kit/kit.odin) lists the kit's nodes in one place (`SURFACE`) and draws them in light and dark from one color token table.
  A node added there without reference images in all four variants fails `tests/metal`.
  Node authoring and layout are documented with the SDK's [`view` package](sdk/view/view.go) and [`view.Table`](sdk/view/table.go).
- **Images and text input are shell-owned.**
  Image nodes carry their encoded bytes, so no extension code or file access paints one; the [`images` package](shell/images/images.odin) owns decoding, limits, and cache eviction, and decoding happens only while a frame is drawn.
  A field is one line of text owned by the shell ([`lineedit`](shell/lineedit/lineedit.odin), [`kit/field.odin`](shell/kit/field.odin)) and reaches the widget only as whole-text `input` events.
  A select opens its options as an overlay drawn by the shell; typing, pasting, cutting, and input-method updates while that list is open do nothing.
  Neither runs a timer, so a focused field and an open list cost nothing while idle.
- **Host states are the shell's own trees.**
  Loading, before a listed widget's first tree, and stopped responding are drawn by the shell in the same kit.
  The error card is the core's tree, not a host state.
  The test driver ([`shell/testdriver`](shell/testdriver/testdriver.odin)) documents its control channel and how it sets host states.
- **Root layout composes by reference.**
  A layout's tree places widgets with `slot(id)` nodes; the shell splices each widget's tree into its slot, so a widget update never re-runs the layout module.
- **Retained, damage-tracked, on-demand painting.**
  The shell's [`retained` store](shell/retained/store.odin) keeps a tree per widget and defers diffing, layout, and draw-list generation until a window is visible.
  It diffs by key and hash and re-lays out only what changed.
  The [`draw` renderer seam](shell/draw/draw.odin) passes damaged regions and ordered operations to a painter; the [Metal painter](shell/metal/painter.odin) requests frames only while a painted frame waits to be shown and draws nothing while no window is visible.
  The popover requests frames through the [`platform` interface](shell/platform/platform.odin) with AppKit invalidation, without a timer or a continuous display link.
  Metal tests need a Metal device in a macOS GUI session ([development setup](docs/development.md)) and compare offscreen renders with the [reference images](tests/metal/testdata); a visual change ships with new images.
- **Text.**
  Shaping and fallback go through Core Text; rasterized glyphs live in a shared atlas that survives popover close, so reopening never re-rasterizes.
  The [`shell/atlas`](shell/atlas/atlas.odin) header states the memory bound and eviction, and [`shell/layout`](shell/layout/layout.odin) states the text-measure interface and sizing rules.
- **Animation is host-owned.**
  Transitions are declared on nodes and run in the shell, so smooth motion never requires calling into Wasm per frame.
- **Input.**
  A click is hit-tested against the retained tree by the [`input` package](shell/input/input.odin); a hit on a kit button with a handler id becomes an `input` message, sent only while the popover is open.
  The core delivers it to the view's `on_event`, then `render`.
  Input for an unknown, error-card, cut-off, or `on_event`-less widget is ignored.
  The [registry launch gate](core/registry/gate.go) holds input and popover-open events until the launch render is done, then replays them in wire order before releasing waiting turns and title lookups.
  Each widget handles its events in order on its own queue, so a slow or hung widget holds up neither the others nor the message loop.
  A button activates only on release inside the captured button, and pressed feedback needs no timer or extension code.
- **The composer is the shell's.**
  The [composer](shell/composer/composer.odin) is the request field at the top of the popover; no extension sees a keystroke and the shell holds no extension code for it.
  It is drawn from its own draw ops, not a view tree, and its editing model, [`textfield`](shell/textfield/textfield.odin), is pure.
  There is no blinking caret, so nothing paints while the popover is idle.
  Composer testing, including native key events, is documented in [`tests/e2e/doc.go`](tests/e2e/doc.go).
- **The header is one top region.**
  The [`header`](shell/header/header.odin) draws the composer and the Keep/Undo bar; the widget column scrolls under it.
- **The composer reports the truth about a turn.**
  Its status follows the core's `turn_status` and `turn_result`.
  Reported changes come from the change session's diff on disk, never from what the agent said.
  A submit the core refuses, or that no wire carried, says "Not started" and keeps the text, and a core that restarts mid-turn ends the turn as failed.
- **Pinned widgets** are additional shell windows rendering the same retained tree, so pinning costs a window, not a second render; showing a pinned window will deliver `shown` to its widget.

## Data flow

- **Launch.**
  After the wire handshake at every core start, including a restart, the [extension registry](core/registry/registry.go) discovers workspace extensions with a `view/` directory, builds and instantiates each view module, and calls its `render` once without waiting for a shell request.
  The registry sends the widget list in extension id order before any trees; trees follow as they become ready.
  The launch render ends when every widget's tree has been sent, not when its `shown` handler returns, so a hung handler in one widget delays neither another widget's first tree nor its input.
  The shell stores these trees until a window is visible; a click before a widget's first tree arrives shows an explicit loading state, the only time the shell has no tree to show.
- **Opening the popover.**
  The shell paints every widget from its retained trees in the first frame, with no round trip.
  It then reports visibility, and the registry queues `shown` for every widget it runs, whose fetch result replaces the old tree in place.
- **Background update.**
  A `background` tick writes to the shared store and posts an update, which the core delivers through `on_message` to the views whose data that tick changed, each followed by a `render`, even while the popover is closed.
  With the popover closed nothing paints and nothing polls: the tick and that re-render are the only work, and the shell only stores the new trees until a window next becomes visible.
- **Agent turn.**
  Composer text goes to the core, and the [turn runner](core/turn/turn.go) rejects an overlapping submit, or one awaiting Keep/Undo, before opening another change session.
  It runs the agent while changed modules rebuild as files land, then derives the reported changes and available actions from the change session.
  Messages for status, result, Stop, and Keep/Undo are in the [wire schema](core/wire/schema.go).
  Cancellation preserves partial changes for Keep or Undo, and a new turn stays blocked while that change session remains open.
  If the agent has started, the runner waits for it to exit and be reaped before reading its final diff.
- **The Keep/Undo bar tells the truth.**
  The [bar](shell/changebar/changebar.odin) reports the change session's diff on disk, and it draws Undo whenever the core offers it; nothing in the shell hides it.
  A press disables the buttons until the answer.
  `change_action_result.open` says whether the session can still be decided: a refusal with `open` true, such as the change session's refusal after a folder repository's `HEAD` moved, puts the buttons back beside the reason, and any other answer closes the bar.
  A turn that changed nothing leaves no bar, and a core restart replaces the bar with a row saying the changes can no longer be decided here.
  Quit and a new turn both wait for the decision.
- **Change marks follow the session.**
  While the agent runs, the registry publishes membership through `session_changes` before refreshing widgets, and the shell marks each created or changed widget "New - not kept yet" or "Edited - not kept yet".
  Keep clears the marks; Undo clears them, removes newly created widgets, and restores edited ones. A widget folder the turn deleted, renamed, or replaced cannot be recreated, as [ADR-0006](docs/adr/0006-change-sessions-are-git-repositories-per-folder.md) records.
  If the final diff cannot be read, known marks remain while the session is open.
  The [retained store](shell/retained/store.odin) adds the badge to the drawn tree and keeps the core's source tree.

## Budgets

These are the targets the design is built to meet.
They are measured on the packaged app on Apple silicon, held by an automated budget test against the packaged build, and treated as regressions when exceeded.
The first implementation spike either confirms each number or revises it in this file with the measurement that justified the change.

| Metric | Target | Basis |
| --- | --- | --- |
| Idle CPU, popover closed, no background task due | < 0.1% of one core averaged over 10 min | No render loop, no polling; the shell sleeps on the run loop and the Go scheduler parks when no goroutine is runnable |
| Host wakeups while idle | at most one per coalesced background tick | All background tasks align to one shared timer grid with the 60-second minimum from baby-menu, so ten extensions wake the machine once a minute, not ten times |
| Memory footprint (`phys_footprint`), shell + core, 10 typical widgets | ≤ 60 MB closed, ≤ 80 MB open | A native Metal shell with no browser engine, one Go runtime, and TinyGo modules of a few hundred KB each |
| Per-instance linear memory | 16 MiB cap by default | Enforced by wazero's memory page limit; growth beyond it fails, and a resulting guest fault is handled as a cut-off |
| Launch render, 10 widgets, warm module and compilation caches | ≤ 300 ms from core start to a first tree per widget in the shell, once per core start | One instantiation from the compilation cache plus one `render` per widget and one layout `render`, each a few milliseconds; the instances it creates are the ones that serve afterwards, so it adds no resident memory beyond the closed budget. A cold cache adds one TinyGo build per uncached module, as in save to updated widget |
| Tray click to complete first frame | ≤ 16 ms p95 | The launch render guarantees retained trees, and with a warm atlas the first frame needs no core round trip and lays out only trees that changed while hidden |
| View tree received to pixels, 10-widget popover | ≤ 4 ms p95 | Key/hash diffing touches only changed nodes; layout and paint are proportional to damage |
| Input to updated pixels | ≤ 16 ms p95 | One socket round trip plus one `on_event` and `render` call, each bounded by the limits below |
| Save to updated widget | ≤ 3 s p50 | TinyGo build time dominates; wazero compile, swap, and the view's next `render` are milliseconds, and its data follows from the `shown` event |

Every number above is read from the product rather than estimated.
Each process counts its own resident size and wakeups from the kernel's accounting, plus what it does ([`shell/hostcounters`](shell/hostcounters/hostcounters.odin), [`core/hostcounters`](core/hostcounters/hostcounters.go)).
The counters are plain integers bumped where the work happens, so they cost nothing at idle, and a release core serves none to the test driver.
[`tests/e2e/idle_test.go`](tests/e2e/idle_test.go) holds the idle rows to them: after launch, after the popover closes, and after a kept turn with the popover closed, nothing paints, no frame is requested, no Wasm call runs, no wire message moves, and wakeups stay at a sleeping process's baseline.
A dev build can be told to run a polling timer, and a second test requires the idle check to report it, so the check is known to catch the regression it exists for.

[`tests/budget`](tests/budget/doc.go) holds the memory and wakeup rows to the packaged app itself, which the idle test cannot: it launches the release bundle with ten view-only widgets on the real menu bar and display, and reads the shell's and the core's `phys_footprint` and wakeups from the kernel at fixed points of opening, scrolling and closing the popover (`make test-budget`).
The memory rows are footprint, not resident size, because resident size counts the clean pages of the shared system libraries every graphical process maps, so it would fail the budget for any app that draws a window.
The wakeup check holds the shell to a few wakeups in a minute with the popover closed and nothing due, and logs the core's count without holding it to a number, because the Go runtime wakes the core in bursts after activity.
The shell's check is written and measures on every run, but is known to fail: the packaged shell wakes about 21 times a minute while idle, because of the state `metal.init` creates ([#152](https://github.com/vicolby/daddy-menu/issues/152)).
The test does not measure the latency rows yet.

## Extension limits

Every call into an extension runs under a deadline, and every host call it makes observes that same deadline plus its own limits.
The core runs each call, including instantiation, with a context deadline and wazero's close-on-context-done, which interrupts guest code even inside a tight loop.
Host functions take the same context, so an expired deadline also cancels an in-flight HTTP request and kills a running process.

| Entry point | Soft (reported as slow) | Hard (cut off) | Reason |
| --- | --- | --- | --- |
| `render` (widget and root layout), `render_settings` | 2 ms | 50 ms | They produce the trees the shell paints; 2 ms leaves most of the 16 ms input budget to the socket, diff, and paint, and 50 ms is three missed frames, the point where a user sees a widget hang |
| `on_event`, `on_message` | 2 ms | 50 ms | Each is followed by a `render` on the input and data paths, so they share its budget |
| Instantiation (runtime init, package initializers, `init()`) | none | 50 ms | Start-up code only initializes state; 50 ms keeps a hung `init()` from holding launch past its 300 ms budget, and a cut-off there is an instantiate failure, handled as in [Build and load](#build-and-load) |
| `snapshot`, `restore` (planned) | none | 50 ms each | State is small plain data; a cut-off swap would proceed with fresh state and say so on the widget |
| Named server action | none | 20 s wall clock | Two full HTTP timeouts, enough for one retry against a slow provider, and short enough that a hung provider shows as unavailable instead of an unexplained wait |
| `background` | none | 30 s wall clock | Half the 60-second minimum tick, so a tick always finishes or is cut off before the next grid tick and ticks never pile up |

- **One call at a time per instance.**
  A wazero module instance does not take concurrent calls, so the core queues calls into each instance and runs them in order.
  Each deadline starts when its call begins executing, not when it is queued, so a call is never cut off for time spent waiting.
  An extension's view and server modules are separate instances, so a slow server action never delays its own widget's `render`, and different extensions run in parallel.
- **Cut off means closed.**
  When a call hits a hard limit or traps (a panic, the memory cap, or an illegal `invoke`), the core closes the instance and fails every call queued behind it rather than replaying them against a fresh instance whose state they were not issued against.
  Each queued `invoke` is answered through `on_message` with a "stopped responding" error, and queued view calls are dropped.
  A server result whose issuing view instance was closed is discarded.
  A cut-off view ignores input and stays stopped until its next `shown` loads a fresh instance.
  A cut-off server is re-instantiated by its next `invoke`; if that fails, the `invoke` is answered with the error.
  A cut-off root layout falls back to the built-in column with the reason visible, and is re-instantiated on the next popover open or widget list change.

Host calls that start work outside the calling instance have their own limits; counts are per call into the extension.
Because calls are serialized and HTTP and process exec are synchronous, a server instance has at most one request or process in flight at a time.

| Host call | Callable from | Count | Time | Output | Reason |
| --- | --- | --- | --- | --- | --- |
| `invoke` (`dm_view`) | `on_event` only, for user input or `shown` | No separate cap; each `invoke` is one server action, queued on the server instance | The named action's 20 s deadline | One `on_message` per `invoke` | Data is fetched only when a person acts or a widget is shown, and `render` and `on_message` cannot `invoke`, so a server result never starts another fetch and no loop exists |
| HTTP request | Server actions and `background` | 16 | 10 s each | 4 MiB response body | A recipe fetches a few endpoints or pages, so 16 covers it and stops a request loop; provider APIs answer in well under a second, so past 10 s the truthful state is unavailable |
| Process exec | Server actions | 4 | 10 s each, then its process group is killed | 1 MiB each for stdout and stderr | Recipes shell out to read a token or run one CLI, and each process is a fork and exec the user pays for; the output a widget parses is kilobytes |
| Filesystem read or write | Server actions | No separate cap | Response wait ends at the call's deadline | 1 MiB per file, whole files only; writes inside the app bundle are refused | Recipes read a token file or keep a small cache, and a 16 MiB instance cannot hold more than a few copies of a larger file; the bundle holds the code the extension runs from, so filesystem host writes must protect it |

HTTP connects directly, ignoring environment proxy settings, and does not follow redirects, so a header the module set is never forwarded to a host it did not name.
An HTTP failure is typed and its text carries no request header, credential, or URL.
A result over its output cap fails the host call with an explicit limit error instead of returning truncated data, so a widget never parses half a response as if it were whole.
Calling rules, cancellation behavior, encodings, typed errors, and path protection are stated in [`sdk/abi/server_host.go`](sdk/abi/server_host.go).

## Security boundaries

- The shell holds no credentials, runs no extension code, and parses wire messages as data with no scripting.
- View modules have no privileged imports; their only route outward is `invoke`, answered with server-action results.
- Server modules hold secrets in their own linear memory and the core; failure text crossing to the shell is sanitized by the core first.
- Packaged runtime state lives under `~/.daddy-menu`: extensions, module and compilation caches, preferences, logs, and agent sessions.
  None of it is written into the app bundle, which holds the shell, the core, and the read-only build toolchain in `Contents/Resources/toolchain`; toolchain provisioning follows [ADR-0002](docs/adr/0002-extensions-are-tinygo-wasm-modules.md).

## Repository layout

| Path | What lives here |
| --- | --- |
| `shell/` | Odin shell: platform layer (AppKit through Objective-C interop), renderer, layout, component kit, generated wire codec and ABI decoder |
| `core/` | Go core: workspace seeder, agent runtime and adapters, change sessions, builder, wazero host, scheduler, socket server |
| `sdk/` | Go SDK, embedded in the core and restored beside the workspace on every launch |
| `extensions/` | Embedded workspace instructions; see the [managed set](core/seed/defaults.go) |
| `release/` | Release packaging and Homebrew tap scripts; see [Releasing](docs/development.md#releasing) |
| `tests/` | Unit, end-to-end, and packaged-app budget tests |

## Tradeoffs

- **The shell rebuilds what a browser gave baby-menu for free.**
  Text input with IME, accessibility through `NSAccessibility`, and the component kit are now ours to write and test.
  This is the price of the resource and rendering principles, and it is paid in the shell once rather than by every widget.
- **Extensions cannot draw arbitrary pixels.**
  A widget is limited to the node set and the kit; a new visual primitive is a host change.
  That keeps extension code off the frame path and every widget on the component kit, at the cost of expressiveness.
- **TinyGo is a subset of Go.**
  Some reflection-heavy and OS-dependent standard library packages do not work.
  TinyGo is not self-contained: it ships its own LLVM-based compiler and wasi-libc, and it also needs a full Go toolchain, because it loads packages through `go list` and compiles against GOROOT's standard library sources.
  The release bundle carries TinyGo (trimmed to its wasip1 needs, about 190 MB), Go (about 210 MB), and wasm-opt (about 16 MB), roughly 420 MB uncompressed; it costs disk and download size, not memory, because it runs only during a build.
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
  A Windows or Linux host can implement the [renderer seam](#rendering), but no production backend for either is designed yet.
- **Per-extension capability grants.**
  Every server module currently gets the full `dm_server` set, matching baby-menu's server actions; the import table makes narrower grants possible without an ABI break if they are ever wanted.
- **State across build swaps.**
  A future `snapshot`/`restore` contract could preserve view state across schema-compatible edits; whether that matches what Fast Refresh gave baby-menu well enough remains open.
