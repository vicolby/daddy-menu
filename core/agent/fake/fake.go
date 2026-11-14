// Package fake is the adapter for the scripted fake agent, a helper process that edits files for tests.
// It speaks a small JSON-lines protocol on the helper's stdio: the core writes one request line, the helper writes update lines and then one end line.
// A helper that exits without an end line has failed.
package fake

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/vicolby/daddy-menu/core/agent"
)

// Adapter runs the helper at Command with Args, in the request's workspace.
type Adapter struct {
	Command string
	Args    []string
}

var _ agent.Agent = Adapter{}

type request struct {
	Session string `json:"session,omitempty"`
	Prompt  string `json:"prompt"`
}

// line is either an update (Update set) or the end (End set).
type line struct {
	Update string `json:"update,omitempty"`
	Text   string `json:"text,omitempty"`
	End    string `json:"end,omitempty"`
	// Session and Error belong to the end line.
	Session string `json:"session,omitempty"`
	Error   string `json:"error,omitempty"`
}

// maxLine bounds one protocol line so a runaway helper cannot grow the core's memory.
const maxLine = 1 << 20

// Run implements agent.Agent.
func (a Adapter) Run(ctx context.Context, req agent.Request, updates func(agent.Update)) agent.End {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(runCtx, a.Command, a.Args...)
	cmd.Dir = req.Workspace
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return failed("start the agent: " + err.Error())
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return failed("start the agent: " + err.Error())
	}
	if err := cmd.Start(); err != nil {
		return failed("start the agent: " + err.Error())
	}

	end, readErr := converse(stdin, stdout, req, updates)
	// Stop the process before Wait so a helper that ignores its end line cannot outlive the run.
	cancel()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return failed("the turn was canceled")
	}
	if readErr != nil {
		return failed(readErr.Error())
	}
	if end == nil {
		var exit *exec.ExitError
		if errors.As(waitErr, &exit) {
			return failed(fmt.Sprintf("the agent exited early: %s", exit.ProcessState))
		}
		return failed("the agent exited without finishing")
	}
	return *end
}

func converse(stdin io.WriteCloser, stdout io.Reader, req agent.Request, updates func(agent.Update)) (*agent.End, error) {
	payload, err := json.Marshal(request{Session: req.SessionID, Prompt: req.Prompt})
	if err != nil {
		return nil, err
	}
	// A helper that exits early closes its stdin, so a failed write is the same early exit and the read below reports it.
	_, _ = stdin.Write(append(payload, '\n'))
	_ = stdin.Close()

	sc := bufio.NewScanner(stdout)
	sc.Buffer(nil, maxLine)
	for sc.Scan() {
		var l line
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return nil, errors.New("the agent sent a malformed line")
		}
		switch {
		case l.End != "":
			reason, ok := stopReason(l.End)
			if !ok {
				return nil, fmt.Errorf("the agent ended with unknown reason %q", l.End)
			}
			return &agent.End{Reason: reason, SessionID: l.Session, Error: l.Error}, nil
		case l.Update == "text":
			updates(agent.Update{Kind: agent.UpdateText, Text: l.Text})
		case l.Update == "tool":
			updates(agent.Update{Kind: agent.UpdateTool, Text: l.Text})
		default:
			return nil, errors.New("the agent sent an unknown line")
		}
	}
	if err := sc.Err(); err != nil {
		return nil, errors.New("the agent sent an unreadable line")
	}
	return nil, nil
}

func stopReason(s string) (agent.StopReason, bool) {
	switch strings.ToLower(s) {
	case "completed":
		return agent.StopCompleted, true
	case "refused":
		return agent.StopRefused, true
	case "failed":
		return agent.StopFailed, true
	}
	return 0, false
}

func failed(msg string) agent.End {
	return agent.End{Reason: agent.StopFailed, Error: msg}
}
