package e2e_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// ARCHITECTURE.md is the oracle: typing, pasting, and input-method updates while a select list is open do nothing;
// a wheel outside the list closes it and still asks for a frame when the column cannot move; Enter chooses a
// highlighted option only when that option is drawn, and otherwise only scrolls it into view.

func composerIdle(t *testing.T, d *driver) {
	t.Helper()
	line := d.query("composer")[0]
	if !strings.Contains(line, `text=""`) || !strings.Contains(line, "state=idle") || !strings.Contains(line, "can_submit=false") {
		t.Fatalf("composer %s", line)
	}
}

func TestTypingPastingAndCompositionWhileASelectIsOpenDoNotReachTheComposer(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	sel := formNode(t, d, abi.KindSelect, 0)
	if got := d.do("click " + formWidget + " " + sel); got != "ok" {
		t.Fatal(got)
	}
	if got := d.query("menu"); len(got) != 3 {
		t.Fatalf("menu did not open: %q", got)
	}
	for _, command := range []string{`type d`, `paste "pasted-token"`, "compose ni", "commit-compose", "cancel-compose"} {
		if got := d.do(command); got != "ok" {
			t.Fatalf("%s: %s", command, got)
		}
	}
	if got := d.query("menu"); len(got) != 3 {
		t.Fatalf("stray text closed the list: %q", got)
	}
	composerIdle(t, d)
	joined := strings.Join(d.query("events"), "\n")
	if strings.Contains(joined, "pasted-token") || strings.Contains(joined, `text="d"`) || strings.Contains(joined, "ni") {
		t.Fatalf("stray text was sent: %s", joined)
	}
	// Enter while the list is open chooses the drawn highlight. That highlight is the value already shown, so the
	// widget hears nothing and the composer is not submitted.
	if got := d.do("selector insertNewline:"); got != "ok" {
		t.Fatal(got)
	}
	if got := d.query("menu"); len(got) != 0 {
		t.Fatalf("Enter left the list open: %q", got)
	}
	if got := eventLines(d, "choose "); len(got) != 0 {
		t.Fatalf("choosing the current value sent %q", got)
	}
	composerIdle(t, d)
	if got := d.do("submit"); got != "ok ignored" {
		t.Fatalf("a following submit sent a draft the list should have swallowed: %s", got)
	}
	if got := d.do("click " + formWidget + " " + sel); got != "ok" {
		t.Fatal(got)
	}
	d.do("pick 1")
	waitForm(t, d, "theme=Dark events=1 last=4:s")
	composerIdle(t, d)
}

func TestWheelingOutsideASelectClosesItAndRepaints(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	sel := formNode(t, d, abi.KindSelect, 0)
	d.do("click " + formWidget + " " + sel)
	if _, ok := glyphRun(t, drawLines(t, d), "Auto"); !ok {
		t.Fatal("the open list is not drawn")
	}
	// y=14 is inside the composer, above the widget column. The form fits the popover, so this wheel cannot move
	// the column. A frame is still due because the list closed.
	if got := d.do("scroll 20 14 40"); got != "ok moved" {
		t.Fatalf("wheel outside the list answered %q, want a frame request", got)
	}
	if got := d.query("menu"); len(got) != 0 {
		t.Fatalf("the list stayed open: %q", got)
	}
	after := d.query("draw-list")
	for _, option := range []string{"Dark", "Auto"} {
		if _, shown := glyphRun(t, after, option); shown {
			t.Fatalf("the closed list still paints %s:\n%s", option, strings.Join(after, "\n"))
		}
	}
	if _, shown := glyphRun(t, after, "Light"); !shown {
		t.Fatal("closing the list erased the select's value")
	}
}

func TestEnterOnAnUndrawnSelectOptionDoesNotChooseIt(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	options := make([]string, 20)
	for i := range options {
		options[i] = fmt.Sprintf("row-%02d", i)
	}
	tree, err := view.Finish(view.Card("Long form", view.Text(strings.Repeat("row\n", 6)), view.Select("row-00", options, 3, []byte("s"))))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.do(fmt.Sprintf("put-tree form %x", tree)); got != "ok stored" && got != "ok unchanged" {
		t.Fatal(got)
	}
	sel := formNode(t, d, abi.KindSelect, 0)
	d.do("click form " + sel)
	point, ok := glyphRun(t, drawLines(t, d), "row-03")
	if !ok {
		t.Fatal("the open list did not draw a middle option to wheel over")
	}
	d.do("selector moveDown:")
	for range 15 {
		if _, shown := glyphRun(t, d.query("draw-list"), "row-01"); !shown {
			break
		}
		reply := d.do(fmt.Sprintf("scroll %s %s 100", formatPoint(point.x+2), formatPoint(point.baseline-2)))
		if reply != "ok" && reply != "ok moved" {
			t.Fatal(reply)
		}
	}
	if got := d.query("menu"); len(got) == 0 {
		t.Fatal("wheeling inside the list closed it")
	}
	if _, shown := glyphRun(t, d.query("draw-list"), "row-01"); shown {
		t.Fatal("the wheel left the highlight on screen")
	}
	if got := eventLines(d, "choose "); len(got) != 0 {
		t.Fatalf("the list already sent %q", got)
	}
	d.do("selector insertNewline:")
	if got := eventLines(d, "choose "); len(got) != 0 {
		t.Fatalf("Enter chose an option that was not drawn: %q", got)
	}
	if got := d.query("menu"); len(got) == 0 {
		t.Fatal("Enter closed the list instead of revealing the highlight")
	}
	if _, shown := glyphRun(t, drawLines(t, d), "row-01"); !shown {
		t.Fatal("Enter did not bring the highlight back on screen")
	}
	d.do("selector insertNewline:")
	waitForm(t, d, "theme=row-01 events=1 last=4:s")
	if got := eventLines(d, "choose "); len(got) != 1 || got[0] != `choose widget=form handler=3 value="row-01"` {
		t.Fatalf("the second Enter sent %q", got)
	}
	composerIdle(t, d)
}

func formatPoint(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64)
}
