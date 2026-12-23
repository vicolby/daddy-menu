// Package turn is the turn runner: submit text, receive status and one result, keep, undo.
// It hides the one-turn lock, the change session lifecycle, the agent lifecycle, refusal as failure, and result derivation.
// Reported changes come from the change session's diff on disk, never from agent prose.
package turn

import (
	"context"
	"errors"
	"github.com/vicolby/daddy-menu/core/sanitize"
	"strings"
	"sync"
	"unicode"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/guidance"
	"github.com/vicolby/daddy-menu/core/wire"
)

// Sender delivers messages to the shell. A *wireserver.Server is one.
type Sender interface {
	Send(msg any) error
}

// Titles names the widgets of changed extensions for the turn result. A *registry.Registry is one.
type Titles interface {
	// Titles returns the display title of each of the extensions ids names that has one. An extension the source does
	// not know, or whose widget has no title, is left out.
	Titles(ctx context.Context, ids []string) map[string]string
	// Known returns the display title of each extension whose widget the source has seen with one, without waiting
	// for a build. A turn takes it before the agent starts, as the titles the widgets showed when it began.
	Known() map[string]string
}

// Config is what a Runner needs.
type Config struct {
	// Workspace is the extension workspace: the change session's subject and the agent's working directory.
	Workspace string
	Sessions  changesession.Adapter
	Agent     agent.Agent
	Out       Sender
	// Titles, when set, supplies the display title each changed extension is reported with. Without it, or for an
	// extension it has no title for, the result carries the extension's id alone.
	Titles Titles
	// Widgets, when set, is told when the agent starts and when it has ended, so the popover can treat a widget the
	// agent is still writing as unfinished.
	Widgets Widgets
}

// Widgets is what the turn runner tells the widget host about a turn. A *registry.Registry is one.
type Widgets interface {
	// BeginTurn runs after the change session opens, before acceptance is reported or the agent starts.
	// ctx cancels any readiness wait when the turn is stopped.
	BeginTurn(ctx context.Context) error
	// EndTurn is called after the agent has exited, before the result is sent. ctx is not canceled by a stopped turn.
	EndTurn(ctx context.Context, changes ...changesession.Change) error
}

// Runner runs at most one turn at a time on one workspace.
type Runner struct {
	cfg   Config
	clean *sanitize.Sanitizer
	wg    sync.WaitGroup

	mu        sync.Mutex
	running   bool
	cancel    context.CancelFunc
	stopped   bool
	pending   changesession.Session
	active    changesession.Session
	sessionID string
	// undone records an Undo whose reminder has not been acknowledged by a returned session ID.
	undone bool
}

// New returns a Runner with no turn running.
func New(cfg Config) *Runner {
	return &Runner{cfg: cfg, clean: sanitize.New(cfg.Workspace)}
}

// Handle acts on a message from the shell and reports whether it was a turn message.
// A submit is decided before Handle returns, and an accepted turn then runs in the background until its result is sent.
// ctx bounds the agent: canceling it stops a running turn.
func (r *Runner) Handle(ctx context.Context, msg any) bool {
	switch m := msg.(type) {
	case wire.TurnSubmit:
		r.submit(ctx, m.Text)
	case wire.TurnStop:
		r.stop()
	case wire.Keep:
		r.change(wire.ActionKeep)
	case wire.Undo:
		r.change(wire.ActionUndo)
	default:
		return false
	}
	return true
}

// Wait blocks until no turn is running.
func (r *Runner) Wait() { r.wg.Wait() }

func (r *Runner) submit(ctx context.Context, text string) {
	runCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	reject := ""
	switch {
	case r.running:
		reject = "a turn is already running"
	case r.pending != nil:
		reject = "keep or undo the last turn's changes first"
	default:
		r.running = true
		r.stopped = false
		r.cancel = cancel
		r.wg.Add(1)
	}
	r.mu.Unlock()
	if reject != "" {
		cancel()
		r.send(wire.TurnStatus{State: wire.TurnRejected, Detail: reject})
		return
	}
	go func() {
		defer cancel()
		r.run(ctx, runCtx, text)
	}()
}

func (r *Runner) run(ctx, agentCtx context.Context, text string) {
	defer r.wg.Done()

	session, err := r.cfg.Sessions.Begin(r.cfg.Workspace)
	if err != nil {
		r.mu.Lock()
		r.running = false
		r.cancel = nil
		r.send(wire.TurnStatus{State: wire.TurnRefused, Detail: r.clean.Clean(err.Error())})
		r.mu.Unlock()
		return
	}
	err = agentCtx.Err()
	if err == nil && r.cfg.Widgets != nil {
		err = r.cfg.Widgets.BeginTurn(agentCtx)
	}
	var end agent.End
	var before map[string]string
	if err != nil {
		end = agent.End{Reason: agent.StopFailed, Error: err.Error()}
	} else {
		r.mu.Lock()
		r.active = session
		r.send(wire.TurnStatus{State: wire.TurnAccepted})
		sessionID := r.sessionID
		before = r.known()
		prompt := guidance.Prompt()
		if r.undone {
			prompt = guidance.AfterUndo()
		}
		r.mu.Unlock()
		end = r.cfg.Agent.Run(agentCtx, agent.Request{Workspace: r.cfg.Workspace, SessionID: sessionID, Prompt: text, Guidance: prompt}, func(u agent.Update) {
			text := u.Text
			if u.Kind == agent.UpdateText {
				text = prose(text)
			}
			r.send(wire.TurnStatus{State: wire.TurnWorking, Detail: r.clean.Clean(text)})
		})
	}

	changes, changesErr := session.Changes()
	if err == nil && r.cfg.Widgets != nil {
		// A stopped turn has a canceled ctx, and its widgets still leave the building state.
		_ = r.cfg.Widgets.EndTurn(context.WithoutCancel(ctx), changes...)
	}

	result := wire.TurnResult{Outcome: wire.OutcomeChangedNothing, Changes: []wire.ChangeEntry{}}
	for _, c := range changes {
		result.Changes = append(result.Changes, entry(c))
	}
	r.title(ctx, result.Changes, before)
	switch {
	case changesErr != nil:
		// The session cannot say what changed, so the turn says nothing about it and leaves the user the choice.
		result.Outcome = wire.OutcomeFailed
		result.Detail = "could not read the changes: " + r.clean.Clean(changesErr.Error())
	case end.Reason != agent.StopCompleted:
		result.Outcome = wire.OutcomeFailed
		result.Detail = r.failureDetail(end)
	case len(changes) > 0:
		result.Outcome = wire.OutcomeChanged
	}

	open := changesErr != nil || len(changes) > 0
	if !open {
		open = sessionOpenAfter(session, session.Keep())
	}
	r.mu.Lock()
	if open {
		r.pending = session
	}
	if end.SessionID != "" {
		// A returned session ID acknowledges the prompt, so the Undo reminder no longer needs retrying.
		r.sessionID = end.SessionID
		r.undone = false
	}
	if r.stopped {
		result.Outcome = wire.OutcomeStopped
		result.Detail = ""
		if changesErr != nil {
			result.Detail = "could not read the changes: " + r.clean.Clean(changesErr.Error())
		}
	}
	result.CanKeep, result.CanUndo = open, open
	r.cancel = nil
	r.active = nil
	r.running = false
	r.send(result)
	r.mu.Unlock()
}

// known is the display title of each extension's widget as the turn begins, or nil without a title source.
func (r *Runner) known() map[string]string {
	if r.cfg.Titles == nil {
		return nil
	}
	return r.cfg.Titles.Known()
}

// title waits for each changed extension's rendered display title. An extension without a known title uses its id.
// An extension the turn updated or removed is also named by the title in before, the one its widget showed when the
// turn began. The core's lifetime bounds the lookup: Stop cancels the agent, not the builds that name its partial changes.
func (r *Runner) title(ctx context.Context, changes []wire.ChangeEntry, before map[string]string) {
	if r.cfg.Titles == nil {
		return
	}
	var ids []string
	for _, c := range changes {
		if c.Surface == wire.SurfaceExtension {
			ids = append(ids, c.Name)
		}
	}
	if len(ids) == 0 {
		return
	}
	titles := r.cfg.Titles.Titles(ctx, ids)
	for i, c := range changes {
		if c.Surface == wire.SurfaceExtension {
			changes[i].Title = cleanTitle(titles[c.Name])
			if c.Kind != wire.ChangeCreated {
				changes[i].Before = cleanTitle(before[c.Name])
			}
		}
	}
}

// cleanTitle is a title made safe to show on one line: line breaks, tabs and other control characters become spaces,
// invalid UTF-8 becomes U+FFFD, runs of spaces collapse, the ends are trimmed, and a cut at wire.MaxTitleRunes lands
// between characters.
func cleanTitle(title string) string {
	title = strings.ToValidUTF8(title, "\uFFFD")
	title = strings.Join(strings.FieldsFunc(title, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
	if runes := []rune(title); len(runes) > wire.MaxTitleRunes {
		title = strings.TrimSpace(string(runes[:wire.MaxTitleRunes]))
	}
	return title
}

// stop requests cancellation without dropping the change session or unlocking the next turn.
// The agent must exit and be reaped before run reports the final diff.
func (r *Runner) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running && r.cancel != nil {
		r.stopped = true
		r.cancel()
	}
}

// failureDetail is why a turn did not finish. The shell already labels it as failed, so a failure's own reason stands
// alone, and only a refusal, or a failure with no reason, says so in words.
func (r *Runner) failureDetail(end agent.End) string {
	text := r.clean.Clean(end.Error)
	switch {
	case end.Reason == agent.StopRefused && text != "":
		return "the agent refused the request: " + text
	case end.Reason == agent.StopRefused:
		return "the agent refused the request"
	case text != "":
		return text
	}
	return "the agent failed"
}

func (r *Runner) change(action uint8) {
	r.mu.Lock()
	session, running := r.pending, r.running
	r.mu.Unlock()

	result := wire.ChangeActionResult{Action: action}
	switch {
	case running:
		result.Detail = "a turn is running"
	case session == nil:
		result.Detail = "there are no changes to " + actionName(action)
	default:
		var err error
		if action == wire.ActionKeep {
			err = session.Keep()
		} else {
			err = session.Undo()
		}
		result.Ok = err == nil
		if err != nil {
			result.Detail = r.clean.Clean(err.Error())
		}
		result.Open = sessionOpenAfter(session, err)
		if !result.Open {
			r.mu.Lock()
			r.pending = nil
			// An Undo that ends the session has rewritten the workspace, even one that could not restore every folder, so it
			// requires a reminder; Keep must preserve one still awaiting acknowledgment.
			r.undone = r.undone || action == wire.ActionUndo
			r.mu.Unlock()
		}
	}
	r.send(result)
}

func sessionOpenAfter(session changesession.Session, err error) bool {
	if err == nil {
		return false
	}
	_, err = session.Changes()
	var refused *changesession.RefusedError
	return !(errors.As(err, &refused) && refused.Reason == changesession.ReasonCompleted)
}

func (r *Runner) send(msg any) {
	// A failed send means the shell is gone; the wire's own done signal ends the core.
	_ = r.cfg.Out.Send(msg)
}

func actionName(action uint8) string {
	if action == wire.ActionKeep {
		return "keep"
	}
	return "undo"
}

// entry converts a change for the wire. A name comes from a file name on disk, which need not be valid UTF-8,
// and the wire carries only valid UTF-8, so invalid bytes become U+FFFD.
func entry(c changesession.Change) wire.ChangeEntry {
	return wire.ChangeEntry{Surface: surface(c.Surface), Name: strings.ToValidUTF8(c.Name, "\uFFFD"), Kind: kind(c.Kind)}
}

func surface(s changesession.Surface) uint8 {
	switch s {
	case changesession.SurfaceExtension:
		return wire.SurfaceExtension
	case changesession.SurfaceLayout:
		return wire.SurfaceLayout
	case changesession.SurfaceSDK:
		return wire.SurfaceSDK
	case changesession.SurfaceInstructions:
		return wire.SurfaceInstructions
	case changesession.SurfaceRecipes:
		return wire.SurfaceRecipes
	}
	return wire.SurfaceOther
}

func kind(k changesession.Kind) uint8 {
	switch k {
	case changesession.KindCreated:
		return wire.ChangeCreated
	case changesession.KindRemoved:
		return wire.ChangeRemoved
	}
	return wire.ChangeUpdated
}

// WorkspaceChanged publishes the active session's membership at the registry refresh boundary.
// An unreadable diff sends no update, preserving the shell's last known membership.
func (r *Runner) WorkspaceChanged() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		return nil
	}
	changes, err := r.active.Changes()
	if err != nil {
		return nil
	}
	entries := make([]wire.ChangeEntry, 0, len(changes))
	for _, c := range changes {
		entries = append(entries, entry(c))
	}
	return r.cfg.Out.Send(wire.SessionChanges{Changes: entries})
}
