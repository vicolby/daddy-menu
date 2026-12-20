package e2e_test

import (
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
)

// A widget whose shown handler never returns is cut off on its own: its sibling's launch tree arrives, the sibling
// takes input, and the hung widget is reported stopped.
func TestHungShownHandlerAtLaunchLeavesASiblingServed(t *testing.T) {
	t.Parallel()
	bin := buildCore(t, "devtrigger")
	home := shortTemp(t)
	installFixture(t, home, "hungshown")
	installFixture(t, home, "counter")
	_, logs, client, _ := startStartupCore(t, bin, home)
	if err := client.Send(wire.Visibility{Visible: true}); err != nil {
		t.Fatal(err)
	}
	var counter []string
	stopped, pressed := false, false
	for !stopped || len(counter) == 0 || !strings.HasPrefix(counter[len(counter)-1], "count=1 ") {
		switch m := startupReceive(t, client).(type) {
		case wire.WidgetTree:
			if m.ExtensionID == "counter" {
				counter = append(counter, earlyCounterState(t, m.Tree))
				if len(counter) == 1 && !pressed {
					pressed = true
					if err := client.Send(wire.Input{ExtensionID: "counter", Handler: 1, Payload: []byte("1")}); err != nil {
						t.Fatal(err)
					}
				}
			}
		case wire.WidgetStopped:
			if m.ExtensionID == "hungshown" {
				stopped = true
			}
		}
	}
	logs.waitFor(`^core: input counter handler=1$`)
	if counter[0] != "count=0 shown=0 last=" || !strings.HasSuffix(counter[len(counter)-1], " last=1") {
		t.Fatalf("counter states %q", counter)
	}
}
