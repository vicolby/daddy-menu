// Package changesession is the safety boundary around every turn.
// A change session records the extension workspace before a turn, then reports the diff on disk, keeps it, or undoes it.
// Adapters (the snapshot adapter, and the git adapter for tracked source) implement Adapter and Session.
// Callers depend only on these interfaces; every destructive operation is guarded inside the adapter that performs it.
package changesession

import "fmt"

// Adapter opens change sessions on a workspace.
type Adapter interface {
	// Begin records workspace as it is now, before a turn edits it.
	// A workspace the adapter cannot safely record returns a *RefusedError.
	Begin(workspace string) (Session, error)
}

// Session is the record of the workspace around one accepted turn.
// Accepting the changes with Keep or completing restoration with Undo completes the session.
// A subsequent cleanup failure is returned as an error but leaves the session completed.
// Every later call returns a *RefusedError with ReasonCompleted.
type Session interface {
	// Changes reports what the turn changed, computed from disk and never from what the agent said.
	// A turn that changed nothing reports an empty slice.
	Changes() ([]Change, error)
	// Keep retains the turn's changes and completes the session.
	Keep() error
	// Undo returns the workspace in place to its state at Begin.
	// A failure before restoration completes leaves the session open, so Undo can be retried.
	// A cleanup failure after restoration completes is returned but does not make Undo retryable.
	Undo() error
}

// Reason is why a change session refused an operation.
type Reason uint8

const (
	// ReasonWorkspaceUnusable is a workspace that cannot safely be recorded or restored.
	ReasonWorkspaceUnusable Reason = iota + 1
	// ReasonUnsupportedEntry is a workspace entry the session cannot record and restore, such as a socket or a device.
	ReasonUnsupportedEntry
	// ReasonCompleted is a call on a session that was already kept or undone.
	ReasonCompleted
	// ReasonDirtyTree is a tracked-source workspace whose repository had uncommitted changes when the session began.
	ReasonDirtyTree
	// ReasonHeadMoved is a tracked-source repository whose HEAD is no longer the commit recorded at Begin.
	ReasonHeadMoved
)

// String returns the reason's human-readable name.
func (r Reason) String() string {
	switch r {
	case ReasonWorkspaceUnusable:
		return "workspace unusable"
	case ReasonUnsupportedEntry:
		return "unsupported entry"
	case ReasonCompleted:
		return "completed"
	case ReasonDirtyTree:
		return "dirty tree"
	case ReasonHeadMoved:
		return "head moved"
	}
	return fmt.Sprintf("reason %d", uint8(r))
}

// RefusedError is an operation a change session refused before destructive workspace changes.
type RefusedError struct {
	Reason Reason
	detail string
}

// Refuse returns a *RefusedError for reason, with detail as its message.
func Refuse(reason Reason, detail string) *RefusedError {
	return &RefusedError{Reason: reason, detail: detail}
}

// Error reports the refusal's detail message.
func (e *RefusedError) Error() string { return e.detail }

// RefuseCompleted returns the refusal for op on a change session that already completed.
func RefuseCompleted(op string) *RefusedError {
	return Refuse(ReasonCompleted, fmt.Sprintf("cannot %s: change session already completed", op))
}
