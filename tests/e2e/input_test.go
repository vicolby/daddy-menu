package e2e_test

import (
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// counterText returns the counter's status line from the tree the shell holds, or "" while it holds none.
func counterText(t *testing.T, d *driver) string { return textWithPrefix(t, d, "counter", "count=") }

// textWithPrefix returns the first string in widget's tree that starts with prefix, or "" while there is none.
func textWithPrefix(t *testing.T, d *driver, widget, prefix string) string {
	t.Helper()
	if head := d.do("tree-bytes " + widget); strings.HasPrefix(head, "error: ") {
		return ""
	} else if head != "ok 1" {
		t.Fatalf("tree-bytes answered %q", head)
	}
	d.replies.Scan()
	raw, err := hex.DecodeString(d.replies.Text())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range tree.Nodes {
		for _, p := range n.Props {
			if p.Type == abi.TypeString && strings.HasPrefix(p.Str, prefix) {
				return p.Str
			}
		}
	}
	return ""
}

// waitCounter polls until the counter's status line is want.
func waitCounter(t *testing.T, d *driver, want string) {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	got := ""
	for time.Now().Before(deadline) {
		if got = counterText(t, d); got == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the counter shows %q, want %q", got, want)
}

// buttonKey returns the key of the counter's button labeled label.
func buttonKey(t *testing.T, d *driver, label string) uint64 {
	t.Helper()
	raw, err := hex.DecodeString(d.query("tree-bytes counter")[0])
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range tree.Nodes {
		if n.Kind != abi.KindButton {
			continue
		}
		for _, p := range n.Props {
			if p.ID == abi.PropText && p.Str == label {
				return n.Key
			}
		}
	}
	t.Fatalf("no %q button", label)
	return 0
}

func click(t *testing.T, d *driver, label string) {
	t.Helper()
	if reply := d.do("click counter " + strconv.FormatUint(buttonKey(t, d, label), 10)); reply != "ok" {
		t.Fatalf("click %s answered %q", label, reply)
	}
}

// This test drives the real shell, the real core, and a Wasm view module through the test driver: a click on a kit
// button reaches on_event, and the re-rendered tree comes back and is drawn.
func TestAClickReachesOnEventAndTheNewTreeIsDrawn(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "counter")
	_, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)

	// Shown at launch: the first render has shown=0, and the render after the event has shown=1.
	waitCounter(t, d, "count=0 shown=1 last=")

	// Shown on every popover open.
	d.do("open-popover")
	waitCounter(t, d, "count=0 shown=2 last=")

	before := counterOf(t, d, "core_messages")
	frames := counterOf(t, d, "painted_frames")
	click(t, d, "Add")
	waitCounter(t, d, "count=1 shown=2 last=x")
	if got := counterOf(t, d, "core_messages") - before; got != 1 {
		t.Fatalf("a click took %d core messages, want one new tree", got)
	}
	deadline := time.Now().Add(hangGuard())
	for counterOf(t, d, "painted_frames") == frames && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if list := strings.Join(d.query("draw-list"), "\n"); !strings.Contains(list, `"count=1 shown=2 last=x"`) {
		t.Fatalf("the re-rendered tree was not drawn:\n%s", list)
	}
}

func TestACutOffViewIgnoresInputAndIsReinstantiatedOnTheNextShown(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "counter")
	_, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)
	waitCounter(t, d, "count=0 shown=1 last=")
	d.do("open-popover")
	waitCounter(t, d, "count=0 shown=2 last=")
	click(t, d, "Add")
	waitCounter(t, d, "count=1 shown=2 last=x")
	addKey := buttonKey(t, d, "Add")

	click(t, d, "Hang")
	l.waitFor(`^registry: counter: on_event stopped responding`)
	deadline := time.Now().Add(hangGuard())
	for !containsLine(d.query("tree-summary counter"), "host=Stopped_Responding") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !containsLine(d.query("tree-summary counter"), "host=Stopped_Responding") {
		t.Fatal("the cut-off view was not shown as stopped")
	}

	// The input is dropped by the core: the view is not touched, and the next shown starts from a fresh instance.
	d.do("click counter " + strconv.FormatUint(addKey, 10))
	d.do("close-popover")
	d.do("open-popover")
	waitCounter(t, d, "count=0 shown=1 last=")
	if containsLine(d.query("tree-summary counter"), "host=Stopped_Responding") {
		t.Fatal("the fresh instance is still shown as stopped")
	}
}
