//go:build devtrigger

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/agent/fake"
	"github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/changesession/gitsession"
	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/hostcounters"
	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/wire"
)

// devTriggerEnv turns the development trigger on in a build made with the devtrigger tag.
// The signal protocol and live-run setup are documented in tests/e2e/doc.go.
const devTriggerEnv = "DM_DEV_TRIGGER"

// fakeAgentEnv names the scripted fake agent helper that stands in for the real agent in a build made with the
// devtrigger tag, so a test can run a turn without a model. The helper is the one the turn runner's tests use, and the
// prompt is its script.
const fakeAgentEnv = "DM_FAKE_AGENT"

// changeSessionEnv set to "git" makes turns run in the tracked-source change session, with the workspace as the git
// work tree, in a build made with the devtrigger tag. No packaged or source-mode workspace is tracked source yet, so
// this is how a test reaches the git guards through the real shell and core.
const changeSessionEnv = "DM_DEV_CHANGE_SESSION"

// countersEnv names the Unix socket a build made with the devtrigger tag serves its host counters on, and pollEnv makes
// it run a polling timer with that period in milliseconds. The shell's test driver reads the socket when it answers
// counters; that read is not a wire message. The timer exists only to prove the idle test catches a poll. The release
// build has neither.
const (
	countersEnv = "DM_CORE_COUNTERS"
	pollEnv     = "DM_CORE_TEST_POLL_MS"
)

// devProbes serves the host counters and starts the injected polling timer, each only when its variable asks.
func devProbes(ctx context.Context, stderr io.Writer) {
	if path := os.Getenv(countersEnv); path != "" {
		if err := hostcounters.Serve(ctx, path); err != nil {
			fmt.Fprintf(stderr, "core: dev counters: %v\n", err)
		} else {
			fmt.Fprintf(stderr, "core: dev counters: serving on %s\n", path)
		}
	}
	if ms, err := strconv.Atoi(os.Getenv(pollEnv)); err == nil && ms > 0 {
		fmt.Fprintf(stderr, "core: dev poll: waking every %d ms\n", ms)
		go func() {
			tick := time.NewTicker(time.Duration(ms) * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
		}()
	}
}

// devAgent is the agent a turn runs: the scripted fake agent when fakeAgentEnv names one, and real otherwise.
// The release build has no such code.
func devAgent(real agent.Agent, stderr io.Writer) agent.Agent {
	command := os.Getenv(fakeAgentEnv)
	if command == "" {
		return real
	}
	fmt.Fprintf(stderr, "core: dev agent: running turns with the scripted fake agent %s\n", command)
	return fake.Adapter{Command: command}
}

// devSessions is the change session adapter a turn runs in: the git adapter when changeSessionEnv asks for it, and the
// snapshot adapter otherwise. The release build has no such code.
func devSessions(snapshot changesession.Adapter, stderr io.Writer) changesession.Adapter {
	if os.Getenv(changeSessionEnv) != "git" {
		return snapshot
	}
	fmt.Fprintf(stderr, "core: dev change session: running turns in the tracked-source (git) change session\n")
	return gitsession.Adapter{}
}

// devTrigger wraps the registry's output to hold trees back, and returns the hook that arms the signals once the
// registry exists. The release build has no such code.
func devTrigger(ctx context.Context, out registry.Sender, stderr io.Writer) (registry.Sender, func(*registry.Registry)) {
	if os.Getenv(devTriggerEnv) == "" {
		return out, func(*registry.Registry) {}
	}
	held := &holdingSender{out: out}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGUSR1, syscall.SIGUSR2)
	fmt.Fprintf(stderr, "core: dev trigger armed: widget trees held, SIGUSR1 releases them, SIGUSR2 re-renders every widget\n")
	return held, func(reg *registry.Registry) {
		go func() {
			defer signal.Stop(signals)
			// Start sends the first trees before its shown deliveries finish. Sync skips
			// busy widgets, so settle those deliveries before handling either signal.
			if err := reg.Settle(ctx); err != nil {
				fmt.Fprintf(stderr, "core: dev trigger: settle: %v\n", err)
				return
			}
			for {
				select {
				case <-ctx.Done():
					return
				case sig := <-signals:
					switch sig {
					case syscall.SIGUSR1:
						n, err := held.release()
						fmt.Fprintf(stderr, "core: dev trigger: released %d held trees err=%v\n", n, err)
					case syscall.SIGUSR2:
						fmt.Fprintf(stderr, "core: dev trigger: re-rendering every widget\n")
						// Simulate an open only if a widget was already stopped when the signal arrived.
						restart := held.anyStopped()
						if err := reg.Sync(ctx); err != nil {
							fmt.Fprintf(stderr, "core: dev trigger: sync: %v\n", err)
						}
						if restart {
							if err := reg.Shown(ctx); err != nil {
								fmt.Fprintf(stderr, "core: dev trigger: shown: %v\n", err)
							}
						}
					}
				}
			}
		}()
	}
}

// holdingSender passes everything but widget trees through, and keeps each widget's latest tree until released.
// A stopped or removed widget drops its held tree, so release does not send that tree afterward.
type holdingSender struct {
	out registry.Sender

	mu       sync.Mutex
	released bool
	order    []string
	latest   map[string]wire.WidgetTree
	// stopped is the widgets last reported cut off, which only a shown event restarts.
	stopped map[string]bool
}

// anyStopped reports whether a widget is reported cut off.
func (h *holdingSender) anyStopped() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.stopped) > 0
}

func (h *holdingSender) track(id string, stopped bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !stopped {
		delete(h.stopped, id)
		return
	}
	if h.stopped == nil {
		h.stopped = map[string]bool{}
	}
	h.stopped[id] = true
}

func (h *holdingSender) Send(msg any) error {
	switch msg := msg.(type) {
	case wire.WidgetStopped:
		h.track(msg.ExtensionID, true)
		h.drop(msg.ExtensionID)
	case wire.WidgetRemoved:
		h.track(msg.ExtensionID, false)
		h.drop(msg.ExtensionID)
	case wire.WidgetTree:
		h.track(msg.ExtensionID, false)
	}
	tree, ok := msg.(wire.WidgetTree)
	if !ok {
		return h.out.Send(msg)
	}
	h.mu.Lock()
	if h.released {
		h.mu.Unlock()
		return h.out.Send(msg)
	}
	if h.latest == nil {
		h.latest = map[string]wire.WidgetTree{}
	}
	if _, seen := h.latest[tree.ExtensionID]; !seen {
		h.order = append(h.order, tree.ExtensionID)
	}
	h.latest[tree.ExtensionID] = tree
	h.mu.Unlock()
	return nil
}

// drop forgets the tree held for id. After release the held set is no longer what goes out.
func (h *holdingSender) drop(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return
	}
	delete(h.latest, id)
	h.order = slices.DeleteFunc(h.order, func(held string) bool { return held == id })
}

// release sends the held trees and lets every later one through.
func (h *holdingSender) release() (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return 0, nil
	}
	h.released = true
	for i, id := range h.order {
		if err := h.out.Send(h.latest[id]); err != nil {
			return i, err
		}
	}
	return len(h.order), nil
}

// devDeadlines gives functional tests scheduling headroom on loaded runners.
// Action keeps its production limit so deadline and queue tests still exercise it.
func devDeadlines(stderr io.Writer) map[string]exthost.Deadline {
	limit, err := time.ParseDuration(os.Getenv("DM_TEST_WASM_DEADLINE"))
	if err != nil || limit <= 0 {
		return nil
	}
	table := exthost.DefaultDeadlines()
	for name := range table {
		if name != exthost.Action {
			table[name] = exthost.Deadline{Hard: limit}
		}
	}
	fmt.Fprintf(stderr, "core: dev Wasm deadline %s\n", limit)
	return table
}
