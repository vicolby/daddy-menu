`VISION.md` is the acceptance policy. Terms are in `GLOSSARY.md`. Layout, the process model, and budgets are in `ARCHITECTURE.md`.

## Agent skills

### Issue tracker

Issues live in GitHub Issues for vicolby/daddy-menu, managed via the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default labels: needs-triage, needs-info, ready-for-agent, ready-for-human, wontfix. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one root `GLOSSARY.md` plus `docs/adr/`. See `docs/agents/domain.md`.

## Commands

`make build`, `make test`, `make lint`. The `Makefile` shows what each runs; `.github/workflows/ci.yml` defines the CI checks.

## Hard rules

Code must not break these:

- The user can always undo. Every accepted turn runs in a change session, and the user cannot be opted out of Undo. A change session on tracked source refuses a dirty tree and refuses Keep or Undo once `HEAD` has moved.
- The interface tells the truth. The Keep/Undo bar reports the change session's diff on disk, never what the embedded agent said. A widget shows real data, or an explicit unavailable, sign-in required, or stale state.
- Idle means idle. With the popover closed and no turn or workspace edit in progress, nothing paints and nothing polls. The only work is a background task an extension declared, plus the re-render of the views whose data that task changed.
- Privileged work and secrets stay in the core. Filesystem, process, network, credential, and token work stays in server modules, and only normalized non-secret data crosses into a view module or the shell. The shell holds no secret and runs no extension code.
- No per-widget host functions. A host function is a generic, versioned host ABI entry, never a function for one widget.

## Testing

- Tests come first for a bug fix or a feature. Docs and metadata are the exception.
- Tests live in `tests/`.
- Undo through the change session, the Keep/Undo diff, and idle cost need end-to-end tests across the shell, the core, and Wasm.

## Maintaining this file

Keep this file for knowledge useful to almost every future agent session in this project.
Do not repeat what the codebase already shows; point to the authoritative file or command instead.
Prefer rewriting or pruning existing entries over appending new ones.
When updating this file, preserve this bar for all agents and keep entries concise.
