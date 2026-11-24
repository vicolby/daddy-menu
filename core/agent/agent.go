// Package agent is the seam between the core and any embedded agent CLI.
// Its shape follows ACP: a prompt goes in, a stream of updates comes out, and one end closes the stream.
// Each built-in adapter translates its CLI's own protocol to this interface, so a native ACP adapter can be added without changing the turn runner.
package agent

import "context"

// Agent runs the embedded agent for one turn.
type Agent interface {
	// Run starts the agent in req.Workspace, delivers each update to updates in order, and returns how the agent stopped.
	// The agent process exists only while Run does: it has exited and been reaped when Run returns.
	// Canceling ctx stops the agent and ends the run as StopFailed.
	// updates is called from Run's goroutine and is never called after Run returns.
	Run(ctx context.Context, req Request, updates func(Update)) End
}

// Request is one turn's input to the agent.
type Request struct {
	// Workspace is the extension workspace, the agent's working directory.
	Workspace string
	// SessionID resumes an earlier agent session. It is empty for the first turn.
	SessionID string
	// Prompt is the composer text.
	Prompt string
	// Guidance is the agent prompt the core sends with every turn, apart from the user's text. An adapter delivers it
	// as the CLI's own system prompt where it has one, so the user's text reaches the agent unchanged.
	Guidance string
}

// UpdateKind is what an update reports.
type UpdateKind uint8

const (
	// UpdateText is text the agent said.
	UpdateText UpdateKind = iota + 1
	// UpdateTool is tool activity, such as an edit in progress.
	UpdateTool
)

// Update is one item of progress from the agent.
type Update struct {
	Kind UpdateKind
	Text string
}

// StopReason is why the agent stopped.
type StopReason uint8

const (
	// StopCompleted is an agent that finished its work.
	StopCompleted StopReason = iota + 1
	// StopRefused is an agent that declined the request.
	StopRefused
	// StopFailed is an agent that crashed, exited early, broke protocol, or was canceled.
	StopFailed
)

func (r StopReason) String() string {
	switch r {
	case StopCompleted:
		return "completed"
	case StopRefused:
		return "refused"
	case StopFailed:
		return "failed"
	}
	return "unknown"
}

// End closes a run.
type End struct {
	Reason StopReason
	// SessionID names the agent session to resume on the next turn. It is empty when the agent has none.
	SessionID string
	// Error is refusal or failure detail for the turn runner to sanitize before display.
	Error string
}

// Missing is the agent of a core that has no adapter installed. Every run fails and says so.
type Missing struct{}

// Run fails without starting a process.
func (Missing) Run(context.Context, Request, func(Update)) End {
	return End{Reason: StopFailed, Error: "no embedded agent is installed"}
}
