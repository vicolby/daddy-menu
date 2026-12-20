package e2e_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/view"
)

// glyphRow returns the y of the glyph run that draws text in a frame, and false when no run draws it.
func glyphRow(frame, text string) (float64, bool) {
	for _, line := range strings.Split(frame, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "glyphs" || !strings.Contains(line, strconv.Quote(text)) {
			continue
		}
		y, err := strconv.ParseFloat(fields[2], 64)
		return y, err == nil
	}
	return 0, false
}

func TestWheelingOverTheWidgetsScrollsATallColumnIntoView(t *testing.T) {
	t.Parallel()
	_, _, d := startDriver(t)
	waitForStarter(t, d)
	rows := make([]view.Node, 30)
	for i := range rows {
		rows[i] = view.Text(fmt.Sprintf("row %d", i+1))
	}
	tree, err := view.Finish(view.Card("Long", rows...))
	if err != nil {
		t.Fatal(err)
	}
	if reply := d.do(fmt.Sprintf("put-tree long %x", tree)); reply != "ok stored" {
		t.Fatalf("put-tree answered %q", reply)
	}
	d.do("open-popover")
	if y, shown := glyphRow(fullFrame(t, d), "row 30"); shown && y < 480 {
		t.Fatalf("the last row is drawn at y=%v before any scroll, so the column fits the popover", y)
	}

	// The wheel over the composer scrolls the composer's text, not the widgets under it.
	if reply := d.do("scroll 180 20 10000"); reply != "ok" {
		t.Fatalf("a wheel over the composer answered %q", reply)
	}
	if reply := d.do("scroll 180 300 10000"); reply != "ok moved" {
		t.Fatalf("a wheel over the widgets answered %q", reply)
	}
	frame := fullFrame(t, d)
	y, shown := glyphRow(frame, "row 30")
	if !shown || y >= 480 {
		t.Fatalf("the last row is not in the popover after scrolling to the end (y=%v, drawn %v):\n%s", y, shown, frame)
	}
	if reply := d.do("scroll 180 300 10"); reply != "ok" {
		t.Fatalf("a wheel past the end answered %q", reply)
	}
	if reply := d.do("scroll 180 300 -10000"); reply != "ok moved" {
		t.Fatalf("a wheel back up answered %q", reply)
	}
	if y, shown := glyphRow(fullFrame(t, d), "row 30"); shown && y < 480 {
		t.Fatalf("the last row is still drawn at y=%v after scrolling back to the top", y)
	}
}

func TestAWidgetATurnCreatesScrollsIntoViewWhenTheColumnIsScrolledPastIt(t *testing.T) {
	t.Parallel()
	d := startComposerIn(t, shortTemp(t))
	rows := make([]view.Node, 30)
	for i := range rows {
		rows[i] = view.Text(fmt.Sprintf("row %d", i+1))
	}
	tree, err := view.Finish(view.Card("Long", rows...))
	if err != nil {
		t.Fatal(err)
	}
	// A host widget named after every other sorts last in the column, so a widget the turn creates lands above it.
	if reply := d.do(fmt.Sprintf("put-tree zzz %x", tree)); reply != "ok stored" {
		t.Fatalf("put-tree answered %q", reply)
	}
	if reply := d.do("scroll 180 300 10000"); reply != "ok moved" {
		t.Fatalf("a wheel over the widgets answered %q", reply)
	}

	askForTheClock(t, d, "")

	frame := fullFrame(t, d)
	bar, barShown := glyphRow(frame, "Keep or Undo to ask again or quit.")
	clock, clockShown := glyphRow(frame, clockText)
	if !barShown || !clockShown || clock <= bar || clock >= 480 {
		t.Fatalf("the created widget is not in view under the bar (clock at y=%v drawn %v, bar at y=%v):\n%s", clock, clockShown, bar, frame)
	}
}
