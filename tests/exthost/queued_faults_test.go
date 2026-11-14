package exthost_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
)

func TestQueuedCallsFailBehindTrapAndMemoryCap(t *testing.T) {
	for _, tc := range []struct {
		name   string
		export string
		reason exthost.Reason
	}{
		{"trap", exthost.Snapshot, exthost.ReasonTrap},
		{"memory cap", exthost.Restore, exthost.ReasonMemory},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newHost(t, exthost.Config{Deadlines: deadlines(5 * time.Second), MemoryPages: 192})
			in, release, active := blockedCall(t, h, exthost.OnMessage, []byte{0})
			_, culprit := queueCall(t, in, context.Background(), tc.export, nil)
			_, first := queueCall(t, in, context.Background(), exthost.Render, nil)
			_, second := queueCall(t, in, context.Background(), exthost.OnEvent, []byte("tap"))

			release()
			if err := <-active; err != nil {
				t.Fatalf("healthy call preceding fault: %v", err)
			}
			original := asCutOff(t, <-culprit)
			if original.Reason != tc.reason || original.Dropped {
				t.Fatalf("culprit = %+v, want active %v cut-off", original, tc.reason)
			}
			for _, errs := range []<-chan error{first, second} {
				cut := asCutOff(t, <-errs)
				if !cut.Dropped || cut.Reason != tc.reason || !errors.Is(cut, original) {
					t.Fatalf("queued call = %+v, want dropped call caused by %v", cut, original)
				}
			}
			assertClosed(t, in)

			healthy := load(t, h, "view")
			if _, err := healthy.Call(context.Background(), exthost.Render, nil); err != nil {
				t.Fatalf("fault affected another instance: %v", err)
			}
		})
	}
}
