package registry_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/registry"
)

// Functional registry tests need scheduling headroom, while the host's default
// deadline policy is checked in tests/exthost. Overrides must reach the real
// Wasm runtime and must still reject invalid limits.
func TestRegistryDeadlineOverridesAreValidatedAndEnforced(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		hard    time.Duration
		invalid bool
		want    string
	}{
		{"invalid", 0, true, ""},
		{"negative", -time.Nanosecond, true, ""},
		{"cutoff", time.Nanosecond, false, "1ns hard deadline"},
		{"headroom", time.Second, false, "v1 count=0 shown=1 last="},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.install(modCounterV1)
			deadlines := registryDeadlines()
			deadlines[exthost.Instantiate] = exthost.Deadline{Hard: tc.hard}
			reg, err := registry.Start(context.Background(), registry.Config{
				Workspace: r.workspace, StateDir: r.stateDir, Out: r.srv,
				Deadlines: deadlines,
			})
			if tc.invalid {
				if err == nil {
					reg.Close()
					t.Fatal("registry accepted a nonpositive hard deadline")
				}
				if !strings.Contains(err.Error(), "deadline") {
					t.Fatalf("wrong validation error: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(reg.Close)
			if tc.name == "cutoff" {
				card := trees(t, r.drain())["counter"]
				if got := strings.Join(texts(t, card.Tree), "\n"); !strings.Contains(got, tc.want) {
					t.Fatalf("instantiate limit was not enforced: %q", got)
				}
				return
			}
			r.waitText("counter", tc.want)
		})
	}
}
