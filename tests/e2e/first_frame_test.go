package e2e_test

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// counterOf reads one named counter from the driver.
func counterOf(t *testing.T, d *driver, name string) int {
	t.Helper()
	for _, line := range d.query("counters") {
		if rest, ok := strings.CutPrefix(line, name+" "); ok {
			n, err := strconv.Atoi(rest)
			if err != nil {
				t.Fatalf("counter %q is %q", name, rest)
			}
			return n
		}
	}
	t.Fatalf("no counter %q", name)
	return 0
}

// waitForHello polls until the core has delivered the hello fixture's real tree, while the popover stays closed.
func waitForHello(t *testing.T, d *driver) {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	for time.Now().Before(deadline) {
		for _, line := range d.query("tree-summary") {
			if strings.Contains(line, "widget=hello ") && strings.Contains(line, "host=nil") {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the hello widget's tree never arrived")
}

// dropCoreWidgets removes the widgets the core delivered at launch, so a test that puts its own trees sees only those.
func dropCoreWidgets(t *testing.T, d *driver) {
	t.Helper()
	waitForHello(t, d)
	if reply := d.do("remove " + helloID); reply != "ok" {
		t.Fatalf("remove %s answered %q", helloID, reply)
	}
}

func TestTheFirstFrameAfterOpenHasTheWidgetAndNeededNoCoreMessage(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t)
	l.waitFor(`shell: connected to core`)
	waitForHello(t, d)
	if got := counterOf(t, d, "painted_frames"); got != 0 {
		t.Fatalf("a closed popover painted %d frames", got)
	}
	before := counterOf(t, d, "core_messages")

	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("open-popover answered %q", reply)
	}
	list := strings.Join(d.query("draw-list"), "\n")
	for _, want := range []string{"damage ", "quad ", `"` + helloTitle + `"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("the first frame lacks %q:\n%s", want, list)
		}
	}
	if got := counterOf(t, d, "painted_frames"); got != 1 {
		t.Fatalf("painted_frames %d after open, want 1", got)
	}
	if after := counterOf(t, d, "core_messages"); after != before {
		t.Fatalf("drawing the first frame needed core messages: %d before open, %d after", before, after)
	}
}

func TestTheShellDrawsHostStatesInAWidgetsPlace(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t)
	l.waitFor(`shell: connected to core`)
	waitForHello(t, d)
	d.do("open-popover")

	for state, want := range map[string]string{"stopped": `"Stopped responding"`, "loading": `"Loading…"`} {
		if reply := d.do("host-state " + helloID + " " + state); reply != "ok" {
			t.Fatalf("host-state %s answered %q", state, reply)
		}
		list := strings.Join(d.query("draw-list"), "\n")
		if !strings.Contains(list, want) || strings.Contains(list, helloTitle) {
			t.Fatalf("%s did not replace the widget with %s:\n%s", state, want, list)
		}
	}
	if reply := d.do("remove " + helloID); reply != "ok" {
		t.Fatalf("remove %s answered %q", helloID, reply)
	}
	if got := d.query("tree-summary"); len(got) != 0 {
		t.Fatalf("a removed widget is still held: %q", got)
	}
	if reply := d.do("host-state " + helloID + " stopped"); !strings.HasPrefix(reply, "error: ") {
		t.Fatalf("host-state of a missing widget answered %q", reply)
	}
}
