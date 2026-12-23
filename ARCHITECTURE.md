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
 │                                                    │ SQLite, git   │ │
 │                                                    └──────┬────────┘ │
 └───────────────────────────────────────────────────────────┼──────────┘
                                    stdio via adapter, per turn   │
                                                  ┌──────────────▼──┐
                                                  │ agent CLI       │
                                                  │ claude/codex/...│
                                                  └─────────────────┘
```

- **Two host processes, one wire.**
  In packaged releases, the shell is the login item; the development bundle follows the separate identity and launch restrictions documented by `BUNDLE` in the [`Makefile`](Makefile).
  The shell spawns the core as a bundled helper, talks to it over a shell-named Unix domain socket with length-prefixed binary frames, and restarts it with a doubling backoff if it dies, reporting each restart. When the next wait would reach the 30 second cap the supervisor stops and reports the core down, and a core that stayed connected for a minute starts the backoff over.
  The core accepts one shell connection and closes the listener; both sides exchange hello frames and log the negotiated protocol version.
  A protocol major mismatch is refused with an error naming both versions; the shell reports a terminal down state rather than retrying. In every down case the shell stays running, so the popover can say how to recover.
  The user quits from the status item's context menu (right-click or control-click, **Quit Daddy Menu**), which the status item's accessibility Show Menu action also opens, or with Cmd+Q while the popover is focused. Command shortcuts in the popover use the event's characters, falling back to the key's unmodified character in the current ASCII-capable layout for non-ASCII text when that translation is available. While a turn is sending or running, or changes await Keep or Undo (including an action awaiting its reply), Quit opens the popover and asks the user to wait or resolve the changes first. Otherwise Quit closes the wire, which the core takes as the shell leaving, waits up to two seconds for the core to exit, stops it if it has not, and then ends the shell. The supervisor spawns nothing after that, so a quit during a restart wait or a down state leaves no core behind.
  The core exits when the socket closes. From spawn, it also watches an inherited pipe on stdin, whose EOF ends the core even before the shell connects, so it can never outlive the shell.
  Two processes rather than one Go c-archive linked into the shell, because a crash in extension hosting, agent handling, or a host function must not take the popover with it, and because keeping secrets in a process that never draws is the same boundary baby-menu drew between main and renderer.
- **Shell survives core restarts.**
  The shell keeps the last view tree per widget for its own lifetime, so a core restart shows the last real render plus an explicit "core restarting" state, never a blank popover.
  The supervisor's restarting and down states are the only new drawing input: the store holds a banner above the widgets, which says "Core restarting" during recovery, and "Core is down" with how to recover (quit and open Daddy Menu again) when retries end or protocol negotiation is refused.
  A reconnect is a fresh launch render with no replay protocol: the new core's `widget_list` drops widgets it no longer lists, each `widget_tree` replaces its widget's tree in place, and the banner clears once every widget in that list has delivered a launch result (`widget_tree`, `widget_stopped`, or `widget_removed`), or immediately for an empty list.
- **Agent CLI only during a turn.**
  With a CLI adapter, the core starts the agent subprocess when a turn is accepted and reaps it before reporting the result.
  The runner retains the returned agent session ID in memory for later turns; restarting the core loses that reference.
  After a successful Undo, subsequent turns use [`guidance.AfterUndo`](core/guidance/guidance.go) until an agent returns a session ID. The reminder asks the agent to inspect current files rather than trust its memory of an earlier undone turn.
  Built-in agent adapters are Go packages in the core, so no Node runtime ships with the app.
  ACP is the shape of the core's agent seam, `core/agent`: a prompt in, a stream of updates out, then one end with a stop reason.
  Each built-in adapter translates its CLI's own protocol to that seam, so a native ACP adapter can be added without changing the turn runner.
  The current [core entry point](core/cmd/core/main.go) uses the [Claude Code adapter](core/agent/claude/claude.go). A core built with the `devtrigger` tag runs the [fake adapter](core/agent/fake/fake.go) instead when `DM_FAKE_AGENT` names the scripted helper; a release build ignores that variable. The same adapter runs the helper in the turn runner's wire-level tests. The composer end-to-end setup is in [`tests/e2e/doc.go`](tests/e2e/doc.go).
  The Claude adapter runs a print-mode `claude` process per attempt with streaming JSON output, in the extension workspace, with permission prompts bypassed because the change session is the safety boundary.
  Automatic settings loading is restricted to project settings; the adapter reads only the extension workspace's `.claude/settings.local.json` for local settings, so repository ancestors and a worktree's main checkout cannot supply local settings.
  It merges instruction exclusions into those local settings and passes them through a private `0600` temporary file, removed after each attempt, so credentials in settings never enter process arguments. The user's text arrives on stdin.
  Source-relative `Read` and `Edit` rules in local `permissions.allow`, `permissions.ask`, and `permissions.deny` retain their workspace targets when moved to that file.
  Instructions in the user's Claude configuration directory and ancestor instruction files and rules outside the workspace are excluded; workspace instructions remain eligible. User-level settings and hooks are not loaded, and skills, slash commands, and MCP servers are disabled.
  The agent prompt rides every turn as the CLI's appended system prompt, so the user's text on stdin reaches the CLI unchanged. [`core/guidance`](core/guidance/guidance.go) assembles it from [`prompt.md`](core/guidance/prompt.md), adding the Undo reminder when needed before "The request follows." The base prompt points at the workspace `AGENTS.md`, which the seeder places as a managed default from [`extensions/AGENTS.md`](extensions/AGENTS.md). Both describe only the host ABI and name only files inside the workspace; [`tests/guidance`](tests/guidance) fails when either points outside it, names a provider, or when an SDK entry point has no mention in the instructions.
  The CLI's own state, meaning session transcripts and its configuration file, lives in `agents/claude` under the runtime state directory (`~/.daddy-menu` packaged), a private `0700` directory, not in the user's `~/.claude`. Instructions under that directory are excluded from the turn.
  The existing sign-in keeps working without a prompt and without a copy: the adapter sets `CLAUDE_CONFIG_DIR` to that directory and, unless the user already set it, sets `CLAUDE_SECURESTORAGE_CONFIG_DIR` to the user's `CLAUDE_CONFIG_DIR` (empty when that is unset), so the CLI reads the same keychain item it would have read before. No credential is read, copied, or written by the core, and none is put on a command line.
  Sessions started before this change stay in `~/.claude` and are not resumed after upgrading, so the next turn starts a fresh conversation.
  When the CLI cannot resume the retained session id, the adapter tells the user and starts a fresh process once.
  Failures are typed (CLI not found, sign-in, rate limit, provider, unreadable output, early exit) and their messages are written by the adapter, so failure text carries no raw provider payload or credential to the shell.
  Tool progress uses fixed activity summaries, never raw tool arguments or unknown tool names.
  A GUI launch inherits launchd's minimal `PATH`, so the adapter uses the shared [login-shell resolver](core/shellpath/shellpath.go) and caches the first result completed before cancellation; a missing CLI is reported with how to install it.
  Cancelling a turn kills the CLI's process group and follows descendants, including tools that start their own process groups.
- **All extensions in one core.**
  Every extension module runs as its own wazero module instance inside the core, not as its own process.
  Wasm already gives each instance separate linear memory and a separate import list, so per-process isolation would multiply memory for no extra boundary.

## Extensions

An extension is a directory `<id>/` in the active workspace (`~/.daddy-menu/extensions` packaged, `<checkout>/.daddy-menu/extensions` in source mode, gitignored), holding Go source against the SDK that the host ships into the workspace.

At each core start, the [seeder](core/seed/seed.go) restores the [managed set](core/seed/defaults.go) before accepting the shell connection.
It creates a missing workspace and writes through an existing workspace symlink without replacing it.
Changed or missing managed files are restored atomically; extra files in host-owned directories are removed, while user extensions outside those directories remain untouched.
Seeding failures are logged with the affected path and do not stop launch.

The module table below describes the target contract. The current [extension host](core/exthost/host.go)
supports view and server modules with the import tables defined in [`sdk/abi/host.go`](sdk/abi/host.go). It delivers `shown` and press events through `on_event` and invoke answers through `on_message`.
The layout kind remains planned. Startup integration is described under [Launch](#data-flow).

| Module | Built from | Exports | Imports it gets |
| --- | --- | --- | --- |
| `view.wasm` | `<id>/view/` | `render` (pure), `on_event` (user input and the host's `shown` lifecycle event), `on_message`, optional `render_settings`, `snapshot`/`restore` | `dm_view` (defined above). Nothing privileged |
| `server.wasm` | `<id>/server/`, optional | `action` dispatches named actions (see `sdk/abi/host.go`); optional `background` remains planned | `dm_server` (defined above), including HTTP (`http`, limits under [Extension limits](#extension-limits)), process exec, and filesystem read/write; shared store and notifications remain planned |
| `layout.wasm` | root `layout/`, optional | `render` | log, clock, the active widget list |

- **Two modules per extension, split by privilege.**
  The view/server split that baby-menu enforced by convention is enforced here by the import table: a view module that wants the network has no function to call.
  Only normalized results of server actions cross into a view.
- **One generic invoke, one host ABI.**
  A view reaches server actions only through `invoke(extension, action, input)`, answered asynchronously through `on_message`.
  `invoke` is callable only from `on_event`: the SDK exposes it only on the context `on_event` receives, and a raw import call from any other export traps like any other guest fault, and a trap is handled as a cut-off (see extension limits).
  New capability is a new, versioned entry in `dm_server` or `dm_view`, never a function for one widget.
  Libraries an extension wants are compiled into its own module, so reach beyond the SDK never grows a host allowlist.
- **Views render purely and fetch on `shown`.**
  `render` is a pure function of view state and never calls `invoke`; server data enters a view only through `on_message`, and every `on_event` and `on_message` is followed by a `render`.
  The host delivers the lifecycle event `shown` through `on_event` after the first `render` at launch, when the popover opens, right after the first `render` of a newly added widget or a fresh view instance that replaces an error card during a registry sync, and right after a build swap of the widget's view or server module. Delivery when a pinned widget window is shown remains planned; a view that wants fresh data will call `invoke` from it.
  User input arrives through `on_event` as before, and `shown` is part of the SDK contract in `sdk/abi` alongside the input event kinds.
  Because `render` and `on_message` cannot `invoke`, a server result can never start another fetch, so a view cannot loop.
- **WASI, minimally.**
  Modules target TinyGo's `wasip1` so the Go standard library works, but the core configures WASI with no preopened directories and no sockets; only clock, random, and stdout/stderr (routed to the extension log) are live.
  The SDK initializes `time.Local` in view and server modules from the host's time zone when each instance starts, so displayed times follow the user's clock. The `zone` host function's buffer and lifetime contract is in [`sdk/abi/host.go`](sdk/abi/host.go); zone selection and UTC fallback are documented in [`core/exthost/zone.go`](core/exthost/zone.go).
- **Contracts have one source.**
  The host ABI, the view tree encoding, and the SDK types are defined once in the Go `sdk/abi` package.
  A generator emits the shell's codecs; the generated files are tracked and CI fails when they are stale, as baby-menu does for `@babymenu/contracts`.
  The wire envelope is host-internal and is defined once in the core wire schema, not in `sdk/abi`; the generator runs on that schema and on the `sdk/abi` view tree encoding.
  Every module records the ABI version it was built against through the [SDK marker contract](sdk/abi/marker.go), and the core refuses to instantiate a module from an unknown major version with a truthful error.
  Modules are reactors (`-buildmode=c-shared`), and the [extension host](core/exthost/host.go) calls their entry points with the signature and memory protocol it documents.
- **Module lifetime.**
  An unchanged module instance stays alive across renders and invokes, so module-scope values remain an ephemeral cache.
  The registry builds and instantiates a server on its first invoke and retains it across registry syncs; source edits follow [Build and load](#build-and-load). Extension removal and registry shutdown close both the view and server instances.
  Background ticks remain planned.

## Build and load

These steps are the build-swap flow.

1. The core watches the workspace with FSEvents, through the [watcher](core/watcher/watcher.go), which debounces and maps changed files to the affected modules: `view/` is the view module, `server/` the server module, and any other path inside an extension, such as its `go.mod` or a shared package, feeds both. Relative local replacements that participate in the build inputs described below also map edits inside the watched workspace to their consuming view and server modules. The SDK, files directly in the workspace such as the agent instructions, and anything under a dot-named entry are ignored. A burst of writes is one batch of modules, so it is one build per module. A new extension with a `view/` directory becomes a widget and builds both present modules before receiving `shown`; deleting an extension removes its widget. FSEvents and the kernel accounting behind the [host counters](core/hostcounters/hostcounters.go) are the core's only cgo, on macOS only.
2. The builder compiles the changed module with `-target=wasip1 -buildmode=c-shared -no-debug`, using the [toolchain policy](docs/adr/0002-extensions-are-tinygo-wasm-modules.md). Output is content-addressed by a hash of the captured input paths, file contents and directory entries, the target package path, the SDK ABI version, the toolchain identity, and the build flags under `~/.daddy-menu/cache/modules/` (a dev-local state directory in source mode); a cache hit skips compilation.
3. wazero compiles the Wasm to native code ahead of instantiation, with a compilation cache on disk under `~/.daddy-menu/cache/wasm/`, so a restart does not recompile unchanged modules.
4. The core instantiates the new module beside the old one, then swaps atomically. Every new instance starts with fresh state; `snapshot` and `restore` remain deferred. The replaced instance closes immediately unless a server action is using it, in which case it closes when that action returns. A changed server is built even if it has never been invoked. The widget follows the `shown` lifecycle described under [Extensions](#extensions), so it fetches its data through the new code.
5. Subject to the turn handling in step 6, a build or instantiate failure leaves the old instance serving and attaches the sanitized error to that widget's card as a status node. The notice appears beneath the old content, wrapping a leaf, row, or table root in a column to keep both visible. A view notice stays while that view keeps serving; server notices survive view failures and recovery until a successful server swap clears them. When there is no view instance to keep serving, as at launch or for a newly added widget, the core sends an error card, its own widget tree, carrying that error as the widget's tree; a server failure is attached to the view's tree or error card. A replacement view's first render must also succeed before it replaces a serving view. Other render or event handler failures without a cut-off produce the error card. A cut-off sends `widget_stopped` instead: the shell shows the stopped-responding host state, and the sanitized reason is logged rather than placed on the card. A pending `invoke` whose server module fails to build or instantiate is answered through `on_message` with that error; a root layout that fails to build, instantiate, or stay within its deadline falls back to the built-in column, and the reason is visible, not just logged.
6. Turns wait for the launch render before editing the workspace. Stop cancels that readiness wait, completing a pre-start turn without starting its agent or waiting for compilation; the app continues its launch render. The turn runner brackets agent execution with registry calls (`BeginTurn`, `EndTurn`). Between those calls, encountered build failures are hidden, whichever extension they are in: a new widget is a card that says "Building…", and a widget that keeps serving its old content gets that line in place of the failure notice. The agent may still be writing the widget, so the failure is not news, and the raw toolchain text never reaches the popover. A failed server build answers its invokes with the same neutral text instead of the compiler's. When the agent has exited, before the result is sent, the core combines the change session diff with all modules built or swapped during the turn and rebuilds them from disk, including edits still waiting for the watcher. It also rebuilds the views of affected servers, retiring their transient Building results. In-flight swaps settle before these final rebuilds; obsolete lazy server builds retry the current generation even after a turn ends. Failed and successful build results from a closed or retired target answer pending invokes with a removal error. A fixed error leaves no trace. A view-only failure keeps the working view with a readable notice, even when the session diff names both modules. If the serving view actually received a neutral Building reply from its own server through `on_message` and its final rebuild fails, the final error replaces that instance so the transient result cannot survive, including when the server has been repaired. Only successful delivery to the current view records that result; replacing the instance clears it. A server-swap notice alone never retires a working view. Already-answered cross-extension callers retain their neutral result until their next invocation or view replacement; turn completion does not revise their past answers. That rebuild survives Turn Stop and is canceled when the core disconnects. A build that still fails is shown as "Couldn't build this widget yet" with a "Show details" button, which the core handles itself (handler id `registry.DetailsHandler`) and which opens the sanitized detail. A failure outside a turn keeps the raw card of step 5.

The builder hashes and compiles the same captured inputs: the enclosing Go module, including manifests, shared packages and embedded assets, plus existing relative local replacement trees outside vendor mode. In automatic vendor mode, it uses the vendored tree without requiring external replacement directories. Manifests and vendor metadata stay byte-identical; `.git` entries and the builder's module cache are excluded. Symlinks in captured trees are rejected, and absolute local replacement targets are unsupported in v1; use relative paths. Unavailable relative replacements are left for the compiler to diagnose if needed. Go workspace mode and user Go configuration are disabled for builds so they cannot redirect compiler inputs.

Cache entries are written to a temporary file and renamed atomically, so an interrupted write cannot publish a partial entry. The builder rewrites paths in its errors before returning them using the [shared sanitizer](core/sanitize/sanitize.go) also used by the registry and turn runner: source diagnostics identify the original files, paths under the module source directory become relative, and the home directory becomes `~`. Sibling paths that merely share a directory prefix stay intact. Compiler file:line messages and their continuation lines survive removal of toolchain wrappers; the builder uses path rewriting alone, while the registry and turn runner also clean control characters and bound text length after rewriting.

Change sessions use the shared [`Adapter` and `Session` interfaces](core/changesession/changesession.go); adapter-specific behavior is documented with the [snapshot](core/changesession/snapshot/snapshot.go) and [Git](core/changesession/gitsession/gitsession.go) implementations.
Recipes and the agent prompt behave exactly as the vision states and as baby-menu implements them; only the language they are written in moves to Go.

## Rendering

The rendering decision that matters most: **extension code produces a view tree, the shell draws it, and no extension code runs per frame.**

- **View tree.**
  `render` returns a flat, versioned binary encoding of nodes with stable keys and per-node content hashes.
  The encoding, supported node kinds, and hash inputs are defined in [`sdk/abi/view_tree.go`](sdk/abi/view_tree.go); grid and path remain planned.
  The SDK builds it in linear memory; the core copies the bytes out once and forwards them, attaching host notices as described under [Build and load](#build-and-load).
  A tree identical to the last one sent (same root hash) is not sent at all, except a widget's next tree after a cut-off, which is sent even when the root hash matches.
- **The component kit lives in the shell.**
  Design tokens and text styles come from [`shell/tokens`](shell/tokens/tokens.odin), and components are drawn by Odin, so every widget matches the host and none ships its own styling engine.
  This is the counterpart of `@babymenu/ui`: a deliberate, tested public surface.
  [`shell/kit`](shell/kit/kit.odin) lists the kit's nodes in one place (`SURFACE`) and draws them, in light and dark, from one color token table.
  A node added there without reference images in all four variants fails `tests/metal`.
  The icon button kit node is drawn as one glyph in the secondary text color at rest; while pressed, it uses the primary text color and a plate behind it. The layout anchors it to the card's top right corner, outside the card's flow, inset from the right edge by `tokens.ICON_BUTTON_INSET`; in a titled card its box is centered on the title's line, so the title, the time, and the icon read as one line, and it is never nearer the top edge than that inset. The card's title is cut short before it. Cards with an icon reserve a header band that keeps flow content below it even with an empty title. Their minimum width includes the icon and its insets, and their preferred width is at least that minimum. The node's encoding and validity rules live in [`sdk/abi/view_tree.go`](sdk/abi/view_tree.go); the SDK's [`view.Card`](sdk/view/view.go) documents conversion of existing Refresh buttons.
  A time requires a direct icon button child on the card; the SDK and both ABI decoders reject it otherwise. A card's update time is a prop of the card itself (`view.Node.Time`, `PropTime`), not a node. The layout draws it in the label style and the secondary text color on the card's top right header band, immediately left of the icon button (`tokens.CARD_TIME_GAP` between them), and vertically centered on the icon's box. It takes no room in the flow. The time is never cut: the title is cut short before it, the header band reserves room for both, and the card's minimum width includes the time, its gap, and the padding.
  The table kit node's rows stack with no gap, and a hairline in the card border color sits on the top edge of every row but the first. A row is as tall as its tallest cell plus `tokens.TABLE_ROW_PADDING_Y` above and below. Column sizing, alignment, overflow, and header styling are documented with [`view.Table`](sdk/view/table.go). Its encoding and decoder-enforced placement rules live in [`sdk/abi/view_tree.go`](sdk/abi/view_tree.go).
  The image kit node carries encoded pictures in the tree, so no extension code or file access is needed to paint it. The SDK's [`view.Image`](sdk/view/view.go) documents authoring and layout; [`sdk/abi/view_tree.go`](sdk/abi/view_tree.go) owns per-image byte and box limits, fit and mask semantics, and validity rules.
  The shell decodes with the system image decoder on first sight, applies orientation metadata to both dimensions and pixels, and caches the bitmap by content. The [`images` package](shell/images/images.odin) owns source-size rejection before pixel decoding, downscaling of accepted sources, bitmap lifetime, and cache eviction rules. The [Metal painter](shell/metal/painter.odin) mirrors pictures into mipmapped textures, accounting for Metal resource allocations including padding. These two caches retain at most 10 MiB of decoded pixels and texture allocations together, plus bounded cache metadata, inside the resident-memory budget below; their byte and entry limits are defined in those packages.
  An image node with no encoded bytes is invalid: both decoders reject it, and the core shows the error card. A widget with no picture shows a view.Status instead of an empty image. Unsupported or corrupt sources, sources exceeding the decoder's size limit, and a full decoded-image cache produce a placeholder plate in the image's box. Metal skips and counts an image if its texture cannot be allocated or fit within the texture cache's limits. Decoding and texture work happens only while a frame is drawn, so an idle shell does none.
  The field and select kit nodes take input without a settings window. A field is one line of text owned by the shell: the focused field edits through [`lineedit`](shell/lineedit/lineedit.odin), which wraps the same pure `textfield` model as the composer. The platform's text input is routed in [`textroute`](shell/textroute/textroute.odin). The text of a field reaches the widget only as an `input` event carrying the whole text, once per edit and never for a composition in progress; the widget answers with a tree, and a value in it that the field already sent leaves the text alone, so a keystroke typed while the answer is in flight is not lost. A select shows its value and a chevron, and a release on it opens a list of its options as an overlay drawn over the column; a click on an option sends a `change` event with the option's text, and any outside click, scroll outside the menu, resize, a new tree of its widget, the select moving, or close of the popover closes the list without telling the widget. Wheel movement over a long list scrolls its options and leaves the highlight where it is; Up and Down move the highlight and scroll it into view. Enter chooses the highlighted option when it is drawn, and otherwise only scrolls it into view so a second Enter can choose it. Escape closes the list. Typing, pasting, cutting, and input-method updates while the list is open do nothing. A field has the keyboard until a click elsewhere, a tree without it, the popover closing, or the core going away; a click elsewhere commits a composition, while removal, closing, and disconnection discard it. Neither node runs a timer: there is no blinking caret, so a focused field and an open list cost nothing while idle.
  Host states are the shell's own trees in the same kit: loading, before a listed widget's first tree arrives, and stopped responding, set with `retained.set_host_state` until the widget's next tree.
  The shell shows the stopped state on receipt of `widget_stopped` (failure behavior is described under [Build and load](#build-and-load)); the test driver sets either state without the core, reports the core state with `core-state`, and `DM_TEST_BACKOFF_MS=initial,cap` in a dev bundle shortens the supervisor's backoff so a test can reach the down state.
  The error card is the core's tree, not a host state.
- **Root layout composes by reference.**
  A layout's tree places widgets with `slot(id)` nodes; the shell splices each widget's tree into its slot, so a widget update never re-runs the layout module.
- **Retained, damage-tracked, on-demand painting.**
  The shell's [`retained` store](shell/retained/store.odin) keeps a tree per widget and defers diffing, layout, and draw-list generation until a window is visible.
  It diffs by key and hash, re-lays out dirty subtrees when their geometry can be spliced safely, and otherwise lays out the affected widget in full.
  The [`draw` renderer seam](shell/draw/draw.odin) passes damaged regions and ordered operations to a painter; its recording painter is the test adapter, and the [Metal painter's package comment](shell/metal/painter.odin) documents its supported operations and canvas rendering.
  The shell feeds it from the core's `widget_list`, `widget_tree`, `widget_stopped`, and `widget_removed` messages, handed from the supervisor's thread to the main thread through a [`session` inbox](shell/session/session.odin); the widget list orders the built-in column.
  The [`app` package comment](shell/app/app.odin) documents the composition root and input routing shared by the shipped shell and the [development test driver](shell/testdriver/testdriver.odin), whose package comment documents the control channel.
  The popover requests frames through the [`platform` interface](shell/platform/platform.odin), using AppKit invalidation without a timer or continuous display link.
  The Metal painter requests frames from a display link only while a painted frame waits to be shown, and draws nothing while no window is visible; host-owned transitions will keep it running when they exist.
  The shell creates it and attaches it to the popover at launch, and paints the retained store into it, with glyphs from the Core Text atlas, whenever the popover opens or a message changes what it holds.
  The painter follows the system appearance, read each time the popover opens.
  Its tests require a Metal device in a macOS GUI session ([development setup](docs/development.md)) and compare offscreen renders with the [reference images](tests/metal/testdata): the quad scene at 1x and 2x, text at 1x and 2x in light and dark, and each kit node, each host state, each core banner, the core's error-card tree, each composer state, and each Keep/Undo bar state in light and dark at 1x and 2x.
  `PATH="$(toolchain/toolchain.sh bin):$PATH" DM_UPDATE_REFERENCES=1 odin test tests/metal` rewrites them, and a visual change ships with the new images.
  How far a pixel may differ is stated in [`tests/metal/png_test.odin`](tests/metal/png_test.odin).
- **Text.**
  The pure shell layout's sizing rules and text-measure interface are documented in [`shell/layout`](shell/layout/layout.odin), with Core Text and fixed-advance adapters.
  Shaping and fallback go through Core Text; rasterized glyphs live in a shared atlas that survives popover close, so reopening never re-rasterizes.
  The [`shell/atlas`](shell/atlas/atlas.odin) module owns the CPU bitmaps: `slot(key)` rasterizes a glyph once per font, glyph, size, backing scale, and quarter-pixel offset, and `take_changes` reports the page regions to upload.
  Coverage pages are alpha tinted by the text color and color pages hold premultiplied BGRA for emoji.
  The memory bound and the page-granular least-recently-used eviction are stated once, in the header of [`atlas.odin`](shell/atlas/atlas.odin).
  The Metal painter only mirrors pages into textures, so a painter made at reopen uploads what the atlas holds and rasterizes nothing; the test driver reports the atlas's rasterization counter.
- **Animation is host-owned.**
  Transitions (value tweens, appear/disappear) are declared on nodes and run in the shell, so smooth motion never requires calling into Wasm per frame.
- **Input.**
  A click is hit-tested against the retained tree by the [`input` package](shell/input/input.odin); a hit on a kit button with a handler id becomes an `input` message, sent only while the popover is open. The message shape is in the [wire schema](core/wire/schema.go). The core's registry `Deliver` calls the view's `on_event`, then `render`, and sends the new tree subject to root-hash deduplication. Input for an unknown, error-card, cut-off, or `on_event`-less widget is ignored; recovery after a cut-off follows [Extension limits](#extension-limits).
  Input and visibility that arrive before the launch render is done wait and are delivered in wire order once it is, and each widget handles its events in order on its own queue, so a slow widget holds up neither the others nor the message loop. The launch render and each registry sync end when every widget's tree has been sent, not when its `shown` handler returns: that `shown` runs on the widget's own queue ahead of any later event for it, outside the registry-wide lock, so a hung handler in one widget delays neither another widget's first tree nor its input. The event encoding is in [`sdk/abi/event.go`](sdk/abi/event.go). The shared button kit draws a pressed state on pointer down, clears it outside the button, and activates only on release inside the captured button. Capture survives unrelated tree updates; a changed or removed button, popover close, or core disconnect cancels it. Layout changes recompute pressed feedback against the latest pointer position. Pressed feedback needs no timer or extension code. Hover styling remains planned.
  The [composer](shell/composer/composer.odin) is the request field at the top of the popover. The shell owns it, so no extension sees a keystroke and the shell holds no extension code for it. It is drawn from its own draw ops and not from a view tree. It grows as text wraps or includes line breaks, up to `MAX_LINES` in [`view.odin`](shell/composer/view.odin), then scrolls vertically. Its editing model, [`textfield`](shell/textfield/textfield.odin), is pure: UTF-8 text with a caret, a selection, marked text, grapheme-cluster movement and deletion, and UTF-16 conversions. The [`platform` layer](shell/platform/text.odin) holds an `NSView` that implements `NSTextInputClient`, which the input method talks to, and the composer's [`input.odin`](shell/composer/input.odin) translates its UTF-16 ranges and selectors. Composer testing, including native key events, is documented in [`tests/e2e/doc.go`](tests/e2e/doc.go). There is no blinking caret: nothing paints while the popover is idle.
  The [`header`](shell/header/header.odin) is the retained store's one top region. It draws the composer and the Keep/Undo bar, a change damages that region's rectangle, and the widgets below move when the composer height changes or the bar appears or clears. The composer, Keep/Undo bar, and widget column share left and right insets from the popover edges. The region stays in place, and a column of widgets taller than the popover scrolls under it with the wheel, cut to the popover below the region and ending an inset above the popover's bottom edge. While the column is scrolled, a hairline (`tokens.SCROLL_EDGE`) across the popover marks the edge it is cut at. When a widget gains a "not kept yet" mark, the column moves the least it can to bring the topmost such widget into view, so the change the bar asks about is in sight, and keeps it there as its trees arrive, through Keep or Undo, until the user scrolls or another widget gains a mark; a mark that stays leaves the column where the user scrolled it.
  Enter, while the composer has the keyboard, sends a `turn_submit` to the core; Shift+Enter inserts a line break. Pasted line breaks are retained, wrapping never changes the request, and submission preserves its leading and trailing whitespace. Input sanitization and size limits belong to [`textfield`](shell/textfield/textfield.odin). Return keys during an input method's marked composition stay with the input method.
  The composer follows the turn from the core's `turn_status` and `turn_result`: sending, then running with the agent's own activity text, optionally stopping after Stop is pressed, then an outcome (changed nothing, failed, or stopped). A successfully completed turn that changed something leaves the status empty, because the Keep/Undo bar says what changed, once; an empty status takes no row, so the field is not followed by a gap. Reported changes come from the change session's diff on disk, never from what the agent said; failure and cancellation come from the turn runner. The field cannot be edited and a submit does nothing while a turn is in flight, but the request remains legible and can be scrolled, selected, and copied. Stop is beside the status line while a turn is in flight and disables after a cancellation request is sent. A submit the core refuses, or that no wire carried, says "Not started" and keeps the text; a core that restarts mid-turn ends the turn as failed. While a turn runs, its status stays on one line; a finished turn's status wraps to show its full sanitized reason when present, with changes listed only in the bar. The Failed label supplies the failure context, so a nonempty failure reason has no redundant failure prefix. A successful Keep or Undo clears the status and collapses its row; a refused action leaves it intact. Keep and Undo remain in the bar below the composer.
- **Pinned widgets** are additional shell windows rendering the same retained tree, so pinning costs a window, not a second render; showing a pinned window delivers `shown` to its widget, so it refreshes without the popover.

## Data flow

- **Launch.**
  After the wire handshake at every core start, including a restart, the [extension registry](core/registry/registry.go) discovers workspace extensions with a `view/` directory, excluding the host-owned SDK and hidden entries. It builds and instantiates each view module and calls its `render` once without waiting for a shell request.
  The registry sends the widget list in extension id order before sending any trees; trees follow as they become ready, independently of list order. The generic messages are defined in the [wire schema](core/wire/schema.go); root-hash deduplication follows [Rendering](#rendering).
  Build, instantiate, invalid-tree, and render failures are presented as in build and load step 5. Registry initialization or workspace discovery failures are logged without stopping the wire connection; a closed shell connection cancels in-flight launch builds.
  Launch-time `shown` delivery and server-result rendering follow [Extensions](#extensions). Root layout rendering remains planned; shell integration status is described under [Rendering](#rendering).
  The shell stores these trees until a window is visible; a click that lands before a widget's first tree has arrived shows an explicit loading state for that widget, the only time the shell has no tree to show.
- **Opening the popover.**
  The shell shows the window and paints every widget from its retained trees in the first frame, with no round trip.
  It then reports visibility, and the core delivers `shown` to each visible widget; a view that wants fresh data calls `invoke` from it, and the server result arrives through `on_message`, followed by a `render` whose tree replaces the old one in place.
- **Background update.**
  A `background` tick writes to the shared store and posts an update, which the core delivers through `on_message` to the views whose data that tick changed, each followed by a `render`, even while the popover is closed, so the retained frame stays the last real render.
  With the popover closed nothing paints and nothing polls: the tick and that re-render are the only work, and while no window is visible the shell only stores the new trees; it diffs, lays out, and paints them when a window next becomes visible.
- **Agent turn.**
  Composer text goes to the core; the [turn runner](core/turn/turn.go) rejects an overlapping submit or one awaiting Keep/Undo before opening another change session.
  It runs the agent while changed modules rebuild as files land (each swapped or new widget receives `shown` and fetches its data), then derives the reported changes and available actions from the change session, using the [wire schema](core/wire/schema.go) for status, result, and Keep/Undo messages.
  Stop uses `turn_stop` from the wire schema. If the agent has started, the runner waits for it to exit and be reaped before reading its final diff. Readiness cancellation and final rebuilds before reporting the outcome follow [Build and load](#build-and-load). Cancellation preserves partial changes for Keep or Undo; a new turn stays blocked while that change session remains open.
  The [Keep/Undo bar](shell/changebar/changebar.odin) is the card under the composer, in the one top region described under [Rendering](#rendering). The [`header`](shell/header/header.odin) routes a press to the part under it. The package documents which inputs supply the bar's changes and notices. The core's result says which actions are available, and the bar draws Undo whenever the core does; nothing in the shell hides it. Each change is named by its widget's display title with the directory name as quieter secondary text, and by the directory name alone when the widget has no title. A row that names a change is in the primary color, before and after the decision; only rows that report a state, such as "Changed on disk", are quieter. Before sending `turn_result`, the core refreshes changed views so their titles reflect source edits even before the watcher's batch arrives. A successful titleless render clears the cached title; removal retains the last title. The title's wire contract is documented on [`ChangeEntry`](core/wire/schema.go). After a decision the rows say what happened to each change, such as "Removed Clock" after Undo. Undo restores the widget as the turn began, so an undone update or removal is named by the title its widget showed then, which the core takes from the titles it knows when the turn starts. While changes await a decision, a line under them says to Keep or Undo before asking again or quitting, since both wait for the decision.
  While the agent runs, the registry publishes change-session membership through `session_changes` before refreshing widgets, even when the rendered tree is unchanged. The shell's `session.drain` marks each widget the session created or changed, "New - not kept yet" or "Edited - not kept yet", with a badge the [retained store](shell/retained/store.odin) adds to the drawn tree while retaining the core's source tree. The final turn result replaces membership when its diff is available; if the final diff cannot be read, known marks remain while the session is open. Keep clears the badges; Undo clears them and the watcher removes newly created widgets, restores edited widgets, and recreates removed widgets. A press sends `keep` or `undo` and disables the buttons until the answer. `change_action_result.open` says whether the session can still be decided: a refusal with `open` true (the tracked-source guard after `HEAD` moved) puts the buttons back beside the reason, and any other answer closes the bar with a row that says how it went. A turn that changed nothing leaves no bar, the next accepted turn clears it, and a core restart replaces it with a row saying the changes can no longer be decided here. The test driver reads it with `changebar` and presses it with `press keep` and `press undo`.

## Budgets

These are the targets the design is built to meet.
They are measured on the packaged app on Apple silicon, held by an automated budget test against the packaged build, and treated as regressions when exceeded.
The first implementation spike either confirms each number or revises it in this file with the measurement that justified the change.

| Metric | Target | Basis |
| --- | --- | --- |
| Idle CPU, popover closed, no background task due | < 0.1% of one core averaged over 10 min | No render loop, no polling; the shell sleeps on the run loop and the Go scheduler parks when no goroutine is runnable |
| Host wakeups while idle | at most one per coalesced background tick | All background tasks align to one shared timer grid with the 60-second minimum from baby-menu, so ten extensions wake the machine once a minute, not ten times |
| Resident memory, shell + core, 10 typical widgets | ≤ 60 MB closed, ≤ 80 MB open | A native Metal shell with no browser engine, one Go runtime, and TinyGo modules of a few hundred KB each |
| Per-instance linear memory | 16 MiB cap by default | Enforced by wazero's memory page limit; growth beyond it fails, and a resulting guest fault is handled as a cut-off |
| Launch render, 10 widgets, warm module and compilation caches | ≤ 300 ms from core start to a first tree per widget in the shell, once per core start | One instantiation from the compilation cache plus one `render` per widget and one layout `render`, each a few milliseconds; the instances it creates are the ones that serve afterwards, so it adds no resident memory beyond the closed budget, and once the server results its `shown` events requested have arrived the core is idle. A cold cache adds one TinyGo build per uncached module, as in save to updated widget |
| Tray click to complete first frame | ≤ 16 ms p95 | The launch render guarantees retained trees, and with a warm atlas the first frame needs no core round trip and lays out only trees that changed while hidden |
| View tree received to pixels, 10-widget popover | ≤ 4 ms p95 | Key/hash diffing touches only changed nodes; layout and paint are proportional to damage |
| Input to updated pixels | ≤ 16 ms p95 | One socket round trip plus one `on_event` and `render` call, each bounded by the limits below |
| Save to updated widget | ≤ 3 s p50 | TinyGo build time dominates; wazero compile, swap, and the view's next `render` are milliseconds, and its data follows from the `shown` event |

The core and shell each expose counters to the development test driver and to the budget test, so every number above is read from the product rather than estimated.
Each process counts its own resident size and its wakeups from the kernel's accounting for it, plus what it does: the shell counts frames requested and painted and wire messages in and out ([`shell/hostcounters`](shell/hostcounters/hostcounters.odin) and the painters' own counters), the core counts wire messages and calls into extension Wasm ([`core/hostcounters`](core/hostcounters/hostcounters.go)). They are plain integers bumped where the work happens, so they cost nothing at idle.
A test reads both through the test driver's `counters` query. The query includes the shell's own counters and the dev core's snapshot as `core_wire_messages`, `core_wasm_calls`, `core_wakeups`, and `core_rss_bytes`, which the driver reads from the socket named by `DM_CORE_COUNTERS`. That socket is not the wire, so the read is not a wire message and is not counted as one. A release core serves none.
[`tests/e2e/idle_test.go`](tests/e2e/idle_test.go) holds the idle rows to them: after launch, after the popover closes, and after a kept turn with the popover closed, over a fixed window nothing paints, no frame is requested, no Wasm call runs, no wire message is sent or received, and wakeups stay at a sleeping process's baseline. A dev build can be told to run a polling timer (`DM_SHELL_TEST_POLL_MS`, `DM_CORE_TEST_POLL_MS`), and a second test requires the idle check to report it, so the check is known to catch the regression it exists for.

## Extension limits

Every call into an extension runs under a deadline, and every host call it makes observes that same deadline plus its own limits.
The core runs each call, including instantiation, with a context deadline and wazero's close-on-context-done, which interrupts guest code even inside a tight loop; host functions take the same context, so an expired deadline also cancels an in-flight HTTP request and kills a running process.

| Entry point | Soft (reported as slow) | Hard (cut off) | Reason |
| --- | --- | --- | --- |
| `render` (widget and root layout), `render_settings` | 2 ms | 50 ms | They produce the trees the shell paints; 2 ms leaves most of the 16 ms input budget to the socket, diff, and paint, and 50 ms is three missed frames, the point where a user sees a widget hang |
| `on_event`, `on_message` | 2 ms | 50 ms | Each is followed by a `render` on the input and data paths, so they share its budget |
| Instantiation (runtime init, package initializers, `init()`) | none | 50 ms | Start-up code only initializes state, so it takes microseconds; 50 ms keeps a hung `init()` from holding launch past its 300 ms budget, and a cut-off there is an instantiate failure, handled as in build and load step 5, including when there is no old instance |
| `snapshot`, `restore` (planned) | none | 50 ms each | State is small plain data, so serializing it takes microseconds; a cut-off swap would proceed with fresh state, as for a schema mismatch, and say so on the widget |
| Named server action | none | 20 s wall clock | Two full HTTP timeouts, enough for one retry against a slow provider, and short enough that a hung provider shows as unavailable instead of an unexplained wait |
| `background` | none | 30 s wall clock | Half the 60-second minimum tick, so a tick always finishes or is cut off before the next grid tick and ticks never pile up |

- **One call at a time per instance.**
  A wazero module instance does not take concurrent calls, so the core queues calls into each instance and runs them in order.
  Invokes from one `on_event` are appended as a single batch per target server, including when that server is already running another call. New server workers start only after all target batches have been queued.
  Each deadline starts when its call begins executing, not when it is queued, so a call is never cut off for time spent waiting; a queued `invoke` waits only for the calls ahead of it on the same server instance, each bounded by its own deadline (up to 30 s behind a `background` tick).
  An extension's view and server modules are separate instances, so a slow server action never delays its own widget's `render`, and different extensions run in parallel.
- **Cut off means closed.**
  When a call hits a hard limit or traps (a panic, the memory cap, or an illegal `invoke`), the core closes the instance and fails every call queued behind it rather than replaying them against a fresh instance whose state they were not issued against.
  Each queued `invoke` is answered through `on_message` with a "stopped responding" error, and queued view calls are dropped. Requests issued after a successful server swap belong to the replacement, including its `shown` fetch, and survive the old instance's cut-off. A server cut-off leaves its view running to handle those errors.
  A server result whose issuing view instance was closed is discarded.
  A cut-off view ignores input and stays stopped through ordinary registry syncs. Its next `shown` loads a fresh instance, calls `on_event`, then renders; that tree is sent as described under [Rendering](#rendering). A view without `on_event` renders directly on recovery.
  The failed server instance is forgotten atomically with taking its pending invokes, so later invokes can use a fresh instance. A cut-off server module is re-instantiated by its next `invoke` (or, once implemented, `background` tick); if that instantiation fails, the `invoke` is answered through `on_message` with the error, as in build and load step 5.
  A cut-off root layout falls back to the built-in column with the reason visible, as in build and load step 5, and is re-instantiated on the next popover open or change to the widget list.

Host calls that start work outside the calling instance have their own limits; counts are per call into the extension.
Because calls are serialized and HTTP and process exec are synchronous, a server instance has at most one request or process in flight at a time.

| Host call | Callable from | Count | Time | Output | Reason |
| --- | --- | --- | --- | --- | --- |
| `invoke` (`dm_view`) | `on_event` only, for user input or `shown` | No separate cap; each `invoke` is one server action, queued on the server instance | The named action's 20 s deadline | One `on_message` per `invoke` | Data is fetched only when a person acts or a widget is shown, and `render` and `on_message` cannot `invoke`, so a server result never starts another fetch and no loop exists |
| HTTP request | Server actions and `background` | 16 | 10 s each | 4 MiB response body | A recipe fetches a few endpoints or pages, so 16 covers it and stops a request loop; provider APIs answer in well under a second, so past 10 s the truthful state is unavailable |
| Process exec | Server actions | 4 | 10 s each, then its process group is killed | 1 MiB each for stdout and stderr | Recipes shell out to read a token or run one CLI, and each process is a fork and exec the user pays for; the output a widget parses is kilobytes |
| Filesystem read or write | Server actions | No separate cap | Response wait ends at the call's deadline; see the ABI contract below for cancellation limits | 1 MiB per file, whole files only; writes inside the app bundle are refused | Recipes read a token file or keep a small cache, and a 16 MiB instance cannot hold more than a few copies of a larger file; the bundle holds the code the extension runs from, so filesystem host writes must protect it |

HTTP connects directly, ignoring environment proxy settings, and does not follow redirects, so a 3xx is the response and a header the module set is never forwarded to a host it did not name. An HTTP failure is typed (limit, timeout, network, or invalid request) and its text carries no request header, credential, or URL.
An HTTP or process result over its output cap fails the host call with an explicit limit error instead of returning truncated data, so a widget never parses half a response as if it were whole.
The process and filesystem host functions' calling rules, cancellation behavior, encodings, typed errors, and path protection are stated in [`sdk/abi/server_host.go`](sdk/abi/server_host.go).

## Security boundaries

- The shell holds no credentials, runs no extension code, and parses wire messages as data with no scripting.
- View modules have no privileged imports; their only route outward is `invoke`, answered with server-action results.
- Server modules hold secrets in their own linear memory and the core; failure text crossing to the shell is sanitized by the core first.
- Packaged runtime state lives under `~/.daddy-menu`: extensions, the SQLite store, module and compilation caches, preferences, logs, snapshots, and agent sessions.
  None of it is written into the app bundle, which holds the shell, the core, and the read-only build toolchain in `Contents/Resources/toolchain`; toolchain provisioning follows [ADR-0002](docs/adr/0002-extensions-are-tinygo-wasm-modules.md).

## Repository layout

| Path | What lives here |
| --- | --- |
| `shell/` | Odin shell: platform layer (AppKit through Objective-C interop), renderer, layout, component kit, generated wire codec and ABI decoder |
| `core/` | Go core: workspace seeder, agent runtime and adapters, change sessions, builder, wazero host, store, scheduler, socket server |
| `sdk/` | Go SDK shipped into each workspace |
| `extensions/` | Shipped managed defaults (starter widget), recipes, and the workspace `AGENTS.md` |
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
