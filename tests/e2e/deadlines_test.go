package e2e_test

import (
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// The scheduling allowance belongs to the development core. A release must
// enforce its normal limits even when it inherits test environment variables.
func TestWasmSchedulingAllowanceIsDevelopmentOnly(t *testing.T) {
	t.Parallel()
	for _, tags := range []string{"devtrigger", ""} {
		t.Run("tags="+tags, func(t *testing.T) {
			_, logs, client, _ := startStartupCore(t, buildCore(t, tags), shortTemp(t), "DM_TEST_WASM_DEADLINE=1ns")
			for {
				msg := startupReceive(t, client)
				if stopped, ok := msg.(wire.WidgetStopped); ok && stopped.ExtensionID == "starter" {
					limit := "50ms"
					if tags != "" {
						limit = "1ns"
					}
					logs.waitFor(`^registry: starter: render stopped responding: it ran past its ` + limit + ` hard deadline$`)
					break
				}
				tree, ok := msg.(wire.WidgetTree)
				if !ok || tree.ExtensionID != "starter" {
					continue
				}
				decoded, err := abi.Decode(tree.Tree)
				if err != nil {
					t.Fatal(err)
				}
				var parts []string
				for _, node := range decoded.Nodes {
					for _, prop := range node.Props {
						if prop.Type == abi.TypeString {
							parts = append(parts, prop.Str)
						}
					}
				}
				text := strings.Join(parts, "\n")
				if tags != "" {
					if !strings.Contains(text, "1ns hard deadline") {
						t.Fatalf("development core ignored the call allowance: %q", text)
					}
				} else if !strings.Contains(text, "Ask for a widget") && !strings.Contains(text, "50ms hard deadline") {
					t.Fatalf("release inherited test limits: %q", text)
				}
				break
			}
		})
	}
}

func TestInvalidWasmSchedulingAllowancesDoNotPreventStartup(t *testing.T) {
	t.Parallel()
	bin := buildCore(t, "devtrigger")
	for _, value := range []string{"invalid", "0s", "-1s"} {
		t.Run(value, func(t *testing.T) {
			_, _, client, _ := startStartupCore(t, bin, shortTemp(t), "DM_TEST_WASM_DEADLINE="+value)
			if _, ok := startupReceive(t, client).(wire.WidgetList); !ok {
				t.Fatal("invalid test allowance prevented registry startup")
			}
		})
	}
}
