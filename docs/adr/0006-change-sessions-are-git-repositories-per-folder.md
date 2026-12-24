# Change sessions are one git repository per extension folder, inside the folder

An extension is one folder, and a change session records each extension folder in its own git repository: a `.git` that Daddy Menu creates inside the folder on first use and owns, rather than copying the workspace aside.
Begin commits what is on disk, so the last commit is the state before the turn. Changes compares the folder with that commit, Keep commits the turn's changes, and Undo resets the folder to the commit Begin recorded and removes the files git does not record, scoped to that folder.
This replaces the snapshot adapter, which copied the whole workspace for every turn, and the earlier git adapter, which ran `git reset --hard` and `git clean -fd` in a repository the user owned.

## Why git, per folder

A copy costs the size of the workspace on every turn, and it must be taught each kind of entry it can fail on. A repository costs only what changed, keeps every kept turn as a commit, and gives each widget a version history for free.
One repository per folder, rather than one for the workspace, keeps Undo scoped: resetting one extension can never touch another, and an extension's history moves with its folder.
Git does the comparison, so Changes is computed from disk and never from what the agent said, and it reports new, deleted, and renamed files without the host walking trees.

## What is an extension folder

Every top-level directory of the workspace is one, the layout included, except `sdk` and `starter`. Both are host-owned and reseeded on every launch, so they are not extensions and have no repository: Changes does not report them, Keep does not record them, and Undo does not touch them. Dot entries such as `.env` and `.claude/settings.local.json` are recorded too. The host's build artifacts and a workspace-root `.git` are excluded too, so a `.cache` directory or `.git` at the workspace root is left alone.
The workspace's own top-level files, such as `AGENTS.md`, are not extensions and have no repository. Begin reads them into memory, and the session reports and restores them from that copy. They are few and small, and a repository for them would be a second kind of folder for the sake of a handful of files.

## Decisions

- **A user's own `.git` gets no special handling.** The `.git` of a folder is where a session keeps its repository, so a user repository there is used as it is, and the session's commits land on its current branch. A repository nested deeper, such as one a turn clones into a widget, gets the same treatment: nested repositories are neither recorded, reported, restored, nor removed, and Undo leaves them in place.
- **Build artifacts are excluded by the host alone.** The patterns are `*.wasm`, `*.test`, `.cache/`, and `.DS_Store`. Every command that decides what a folder holds names them itself, and none consults a `.gitignore`: a workspace `.gitignore` or a negation such as `!*.wasm` can neither hide a source file from Changes nor bring an artifact back. The patterns are also written to the repository's `info/exclude`, inside `.git`, rewritten at every Begin. Artifacts are neither reported, kept, nor undone. Undo removes a folder the turn created whole, artifacts included, since the folder is the turn's own.
- **The user's git configuration stays out of it.** Every command runs with a minimal environment: no inherited `GIT_*` variable, no user or system configuration, no hooks, no signing, and `info/attributes` switching off line-ending, filter, and ident conversion, so the bytes recorded are the bytes on disk. Repository-level settings that would redirect git, such as `core.worktree` and `core.bare`, are overridden on the command line. The commit identity is fixed: `Daddy Menu <daddy-menu@localhost>`.
- **Special files have defined behavior.** Git records files, symlinks, and the executable bit, and skips sockets, named pipes, and device nodes. Begin accepts a workspace that holds one, and standalone special entries are neither reported, recorded, restored, nor removed, except that Undo removes one inside a directory the turn created along with that directory. Undo still restores a recorded file replaced by a special entry. Inside a folder git applies that rule, and `tests/changesession` creates a real named pipe and socket in each place. At the workspace top level the adapter applies it with `RecordableMode`. As a captain-accepted testing exception, no real device node is tested because creating one needs root; device modes are covered by the classification test.
- **State between turns belongs to the next turn.** Begin commits whatever differs on disk from the last commit, such as a hand edit or the seeder's repairs, so Undo returns to that state and never discards it. The seeder owns `sdk` and `starter` whole, so a `.git` in either is a stray it removes.
- **Keep and Undo refuse once `HEAD` has moved.** If anyone commits in a folder's repository while a turn waits, Undo would reset past their commit, so both refuse until `HEAD` is back. A Keep that committed some folders and failed on another accepts the commits it made itself, so a retry finishes the job and Undo can still undo them.
- **A turn that deletes an extension folder takes its history with it.** This is a captain-accepted exception to the always-undo guarantee. The repository is inside the folder, so deleting, renaming, replacing, or emptying the folder, or removing its `.git`, leaves nothing to restore it from. Undo cannot bring such a folder back and says so: it restores every other folder and the workspace's files, ends the session, and returns an error naming each folder it could not restore. Changes still reports the folder as removed, so the bar tells the truth before the user decides. Keep commits the folders that remain; there is nothing to commit for a folder that no longer exists. No machinery tries to cover this case.

## Accepted risk

The session does not defend against an agent that deliberately works around it: rewriting or deleting a `.git`, staging an artifact by hand, committing in a folder's repository, writing a `.gitignore`, or swapping the workspace root for a link. If the agent wants to do something, it can, and architectural simplicity has priority over guarding against it. Repositories also keep git's default file permissions, so a recorded file can be readable by other local users on a machine where the workspace itself is.

## Consequences

Git does not record empty directories, directory modes, or permission bits other than the executable bit, so Undo does not restore them below an extension folder's top level, and a restored file takes the default mode. An extension folder's own mode is recorded at Begin, reported when it changes, and restored by Undo.
On a case-insensitive volume git treats a rename that changes only a name's case as no change, so Changes does not report one inside a folder.
Undo removes untracked files and untracked directories, empty ones included, with `git clean -fd`, so a directory the turn created does not outlive Undo unless it holds a build artifact or a nested repository, which `git clean -fd` leaves in place. Changes does not report an empty directory.
A folder that cannot be written to cannot hold a repository, so Begin refuses a workspace with one and names the folder.
Git must be installed. It comes with the Command Line Tools, which the app already needs, and Begin refuses with that instruction when it is missing.
Repositories grow with every kept turn and are never compacted. Automatic maintenance is off so no git process runs in the background; compacting them is future work.
