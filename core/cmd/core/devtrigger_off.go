//go:build !devtrigger

package main

import (
	"context"
	"io"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/registry"
)

// devAgent is the release build's no-op: a turn always runs the real agent, whatever the environment says.
// The scripted fake agent lives in devtrigger_on.go, behind the devtrigger build tag.
func devAgent(real agent.Agent, _ io.Writer) agent.Agent {
	return real
}

// devSessions is the release build's no-op: a turn always runs in the snapshot change session, whatever the environment
// says. The tracked-source session switch lives in devtrigger_on.go, behind the devtrigger build tag.
func devSessions(snapshot changesession.Adapter, _ io.Writer) changesession.Adapter {
	return snapshot
}

// devTrigger is the release build's no-op: the registry talks straight to out and nothing listens for a trigger.
// The development trigger lives in devtrigger_on.go, behind the devtrigger build tag.
func devTrigger(_ context.Context, out registry.Sender, _ io.Writer) (registry.Sender, func(*registry.Registry)) {
	return out, func(*registry.Registry) {}
}

// devProbes is the release build's no-op: the core serves no counters and runs no polling timer, whatever the
// environment says. The probes live in devtrigger_on.go, behind the devtrigger build tag.
func devProbes(_ context.Context, _ io.Writer) {}

// devDeadlines leaves release limits unchanged, regardless of the environment.
func devDeadlines(_ io.Writer) map[string]exthost.Deadline { return nil }
