//go:build devtrigger

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/wire"
)

// devTriggerEnv turns the development trigger on in a build made with the devtrigger tag.
// With it set, the core withholds every widget tree until SIGUSR1, which shows the loading state in the shell, and
// re-renders every widget on each SIGUSR2, which cuts off a widget whose view stops responding on a later render.
const devTriggerEnv = "DM_DEV_TRIGGER"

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
						if err := reg.Sync(ctx); err != nil {
							fmt.Fprintf(stderr, "core: dev trigger: sync: %v\n", err)
						}
					}
				}
			}
		}()
	}
}

// holdingSender passes everything but widget trees through, and keeps each widget's latest tree until released.
type holdingSender struct {
	out registry.Sender

	mu       sync.Mutex
	released bool
	order    []string
	latest   map[string]wire.WidgetTree
}

func (h *holdingSender) Send(msg any) error {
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
