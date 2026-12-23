# daddy-menu

A menu-bar app one person grows by asking an embedded coding agent for widgets, which land as extensions in their own workspace and can always be undone.
This glossary names the parts of that loop: the host, the extensions it runs, the turns that change them, and the states the popover may truthfully show.

## Language

### Host

**Host**:
The daddy-menu app itself, made of the shell and the core, which the embedded agent never edits and which stays immutable at runtime.
_Avoid_: platform, runtime, app core

**Shell**:
The native host process that owns the tray icon, the popover and pinned windows, and draws every pixel, while holding no secret and running no extension code.
_Avoid_: renderer, frontend, UI process

**Core**:
The host process that runs the embedded agent, change sessions, extension builds, and every extension module, and never draws.
_Avoid_: main process, backend, server

**Wire**:
The single connection between the shell and the core, carrying view trees down and input up.
_Avoid_: bridge, IPC channel

**Wire test client**:
The headless Go client library in the test suite that speaks the shell side of the wire so core features test end to end without Odin, windows, or drawing.
_Avoid_: test shell, headless shell, fake shell

**Popover**:
The window the tray icon opens, holding the composer, the Keep/Undo bar, and every widget.
_Avoid_: dropdown, panel

**Pinned widget**:
A widget shown in its own always-visible shell window outside the popover, drawing the same retained tree.
_Avoid_: desktop widget

**Composer**:
The request field at the top of the popover, where the user writes the plain-English request that starts a turn, and the status line under it.
_Avoid_: chat box, prompt input

### Extensions

**Extension**:
A self-contained unit of capability in the extension workspace, identified by its extension id, built by the host into a view module and an optional server module.
_Avoid_: plugin, add-on, app

**Extension workspace**:
The active directory holding every extension, the root layout, the SDK, the workspace agent instructions, and the recipes, and the only place the embedded agent edits.
_Avoid_: extensions folder, project

**Widget**:
What an extension shows: the part of the popover or a pinned window that the extension's view module describes and the shell draws.
_Avoid_: plugin, tile, applet

**View module**:
The unprivileged half of an extension, which turns view state into view trees and reaches outward only by invoking server actions.
_Avoid_: renderer module, components, client

**Server module**:
The optional privileged half of an extension, which holds its server actions and background task and is the only place filesystem, process, network, credential, and token work happens.
_Avoid_: backend, server.ts

**Server action**:
A named privileged operation in a server module that a view module invokes and whose normalized, non-secret result returns to the view.
_Avoid_: capability, IPC handler, endpoint

**Invoke**:
The one generic request a view module makes for a server action, allowed only in response to user input or a shown event.
_Avoid_: call, fetch, capabilities.invoke

**Background task**:
Periodic work an extension declares in its server module, run by the host on a shared timer grid whether or not the popover is open.
_Avoid_: background job, poller, cron

**Background tick**:
One run of a background task, after which the views whose data it changed re-render.
_Avoid_: background refresh

**Shared store**:
The one local store that server modules share for data that must outlive a build swap or a restart.
_Avoid_: db, database, local storage

**Root layout**:
The optional workspace-level module that arranges widgets on the popover canvas by referencing them through slots.
_Avoid_: custom layout, layout.tsx

**Slot**:
A placeholder in a root layout that names one widget, into which the shell places that widget's tree.
_Avoid_: renderWidget

**Built-in column**:
The host's default arrangement of widgets in one column, used when there is no root layout or the root layout fails.
_Avoid_: default layout, fallback layout

**Settings section**:
An extension's own body on the settings page, framed by the host, through which the user configures that extension.
_Avoid_: settings page, preferences panel

**Host ABI**:
The stable, versioned contract of everything an extension can call and must export, and the only way capability reaches an extension.
_Avoid_: bridge, preload, contracts

**Host function**:
One entry in the host ABI that the core implements for extensions to call, added only as a generic capability and never for one widget.
_Avoid_: host import, bridge method, preload method, IPC channel

**SDK**:
The Go library shipped into the extension workspace that extensions are written against, carrying the host ABI's types.
_Avoid_: contracts, env types

**Build swap**:
Replacing a running extension module with a freshly built one after a workspace edit. Failure handling follows [Build and load](ARCHITECTURE.md#build-and-load).
_Avoid_: hot reload, Fast Refresh

### Rendering

**View tree**:
The plain data a view module or root layout returns to describe what to show, which the shell draws and which carries no code.
_Avoid_: DOM, component tree, JSX

**Component kit**:
The host-owned set of design tokens, text styles, and components the shell draws, so every widget matches the host.
_Avoid_: design system, UI library, @babymenu/ui

**Retained tree**:
The last view tree the shell holds for each widget, shown immediately when a window opens and kept through core restarts.
_Avoid_: cached render, snapshot

**Shown event**:
The host's signal to a widget's view that it is being shown, the one occasion besides user input on which a view may fetch fresh data.
_Avoid_: view refresh, refreshView, mount

**Frame path**:
The shell's work from an input or a window becoming visible to updated pixels, on which no extension code ever runs.
_Avoid_: render loop

**Launch render**:
The render of every widget at each core start, before the first click, so the shell holds a tree for every widget.
_Avoid_: warm-up, preload

### Agent loop

**Embedded agent**:
The user's own authenticated coding agent CLI, run by the core only while a turn runs, to edit the extension workspace.
_Avoid_: assistant, bot, harness

**Agent session**:
The ongoing conversation with the embedded agent that each turn resumes.
_Avoid_: chat, change session

**Turn**:
One request from the composer, from its acceptance until the core reports its result, with at most one turn running at a time.
_Avoid_: run, send, job, prompt

**Change session**:
The record of the extension workspace around one accepted turn, whose diff is what the Keep/Undo bar reports and what Undo reverses.
_Avoid_: transaction, checkpoint, agent session

**Keep**:
The user's choice to retain a turn's recorded changes, made by hand or automatically when the user opted into that.
_Avoid_: save, accept, approve, commit

**Undo**:
The user's choice to return the extension workspace to its state before a turn, which the user can never be opted out of.
_Avoid_: rollback, revert, reject

**Keep/Undo bar**:
The popover control that reports what a turn actually changed on disk and offers Keep and Undo. Its titles, widget marks, and decision states follow [the turn data flow](ARCHITECTURE.md#data-flow).
_Avoid_: diff view, approval prompt

### Defaults and guidance

**Managed defaults**:
The files the host ships into the extension workspace and repairs on every launch, never deleting a user extension.
_Avoid_: bundled extensions, presets, seeds

**User extension**:
An extension that exists because the user asked for it, as opposed to a managed default.
_Avoid_: custom extension, generated extension

**Starter widget**:
The onboarding widget and the only widget in the shipped defaults. Its visibility follows [the default policy](VISION.md#the-default-is-empty).
_Avoid_: hello-world, demo widget

**Guidance**:
The embedded agent's prompt, the workspace agent instructions, and the recipes, together held to the same standard as the runtime.
_Avoid_: docs, prompt engineering

**Recipe**:
A self-contained implementation spec bundled in the extension workspace that tells the embedded agent how to build one kind of widget against a real source.
_Avoid_: template, example, guide

**Provider**:
An external service or tool whose real data a widget shows.
_Avoid_: vendor, backend

### Truthful states

**Unavailable**:
The state a widget shows when its real source cannot be read, instead of fabricated or substituted data.
_Avoid_: empty, error, offline

**Sign-in required**:
The state a widget shows when its real source needs the user to authenticate before it can be read.
_Avoid_: logged out, unauthorized

**Stale**:
The marking on data a widget shows that is no longer current, instead of passing it off as fresh.
_Avoid_: cached, outdated

**Stopped responding**:
The host state shown when a widget's view instance was cut off. Recovery and server cut-offs follow the [extension limits](ARCHITECTURE.md#extension-limits).
_Avoid_: crashed, frozen, hung

**Error card**:
The core's own widget tree shown in place of a failed view. Presentation and instance retention follow [Build and load](ARCHITECTURE.md#build-and-load).
_Avoid_: error boundary, crash screen, host-generated card

### Resources and limits

**Idle**:
The state of a launched app with the popover closed and no turn or workspace edit in progress, in which only due background ticks and their re-renders run.
_Avoid_: sleep, background mode

**Budget**:
A stated target for memory, idle CPU, wakeups, or rendering speed, measured on the packaged app, whose breach is a regression.
_Avoid_: goal, SLA

**Extension limit**:
A host-enforced bound on an extension's call time, memory, or host function use, where passing a call's soft deadline is reported as slow, passing its hard deadline or the memory cap causes a cut-off, and passing a host function cap fails that host call with a limit error.
_Avoid_: quota, throttle

**Cut-off**:
The host closing one view, server, or root layout module instance that passed a hard deadline or trapped, failing its queued calls rather than replaying them.
_Avoid_: kill, crash, timeout

**Packaged app**:
The app as users install it, on which budgets are measured and releases are proven. Current signing and platform support follow [Releasing](docs/development.md#releasing).
_Avoid_: release build, dev build
