package e2e_test

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

const formWidget = "form"

// formNode is the key of the first node of kind in the form widget's painted tree, and which of its kind it is.
func formNode(t *testing.T, d *driver, kind abi.NodeKind, nth int) string {
	t.Helper()
	raw, err := hex.DecodeString(d.query("tree-bytes " + formWidget)[0])
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range tree.Nodes {
		if n.Kind != kind {
			continue
		}
		if nth == 0 {
			return strconv.FormatUint(n.Key, 10)
		}
		nth--
	}
	t.Fatalf("no node of kind %v", kind)
	return ""
}

func waitForm(t *testing.T, d *driver, want string) {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	got := ""
	for time.Now().Before(deadline) {
		if got = textWithPrefix(t, d, formWidget, "name="); strings.Contains(got, want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the form shows %q, want it to contain %q", got, want)
}

func startForm(t *testing.T, env ...string) (*driver, *logs) {
	t.Helper()
	home := shortTemp(t)
	installFixture(t, home, "form")
	_, l, d := startDriverIn(t, home, env...)
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")
	waitForm(t, d, "name=Ada city= theme=Light events=0")
	return d, l
}

func fieldLine(t *testing.T, d *driver) string {
	t.Helper()
	lines := d.query("field")
	if len(lines) != 1 {
		t.Fatalf("no field has the keyboard")
	}
	return lines[0]
}

func eventLines(d *driver, prefix string) []string {
	var out []string
	for _, e := range d.query("events") {
		if strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}

// A click gives a field the keyboard in place of the composer, and every edit reaches the widget as the field's whole
// text, through the real shell, core and Wasm module. The widget's answer shows it was received.
func TestAFieldTakesTheKeyboardAndTheWidgetReceivesEachEdit(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	name := formNode(t, d, abi.KindField, 0)
	if got := d.do("click " + formWidget + " " + name); got != "ok" {
		t.Fatal(got)
	}
	line := fieldLine(t, d)
	for _, want := range []string{`text="Ada"`, "caret=3", "composer_focused=false"} {
		if !strings.Contains(line, want) {
			t.Fatalf("after the click %q has no %s", line, want)
		}
	}
	d.do("type !")
	waitForm(t, d, "name=Ada! ")
	if got := eventLines(d, "input "); len(got) != 1 || got[0] != `input widget=form handler=1 payload=6e value="Ada!"` {
		t.Fatalf("the shell sent %q", got)
	}
	d.do("key delete-backward")
	waitForm(t, d, "name=Ada city=")
	d.do("key select-all")
	d.do("type Grace")
	waitForm(t, d, "name=Grace city=")
	if got := eventLines(d, "input "); len(got) != 3 {
		t.Fatalf("each edit is one message, got %q", got)
	}
	// Moving the caret changes no text, so it says nothing to the widget.
	d.do("key move-home")
	if got := eventLines(d, "input "); len(got) != 3 {
		t.Fatalf("a caret move reached the widget: %q", got)
	}
	// A line break pasted into a one line field is a space.
	d.do(`paste "a\nb"`)
	waitForm(t, d, "name=a bGrace city=")
}

func TestAnEmptyFieldShowsItsPlaceholder(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	placeholder, ok := glyphRun(t, drawLines(t, d), "City")
	if !ok || placeholder.fill != "Text_Secondary" {
		t.Fatalf("placeholder %+v %t", placeholder, ok)
	}
	city := formNode(t, d, abi.KindField, 1)
	d.do("click " + formWidget + " " + city)
	d.do("type Manila")
	waitForm(t, d, "city=Manila")
	if _, shown := glyphRun(t, drawLines(t, d), "City"); shown {
		t.Fatal("the placeholder is drawn over text")
	}
}

// A composition in progress is shown but is not text the widget has, until the input method commits it.
func TestACompositionInAFieldReachesTheWidgetOnlyWhenCommitted(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	d.do("click " + formWidget + " " + formNode(t, d, abi.KindField, 0))
	d.do("key select-all")
	d.do("compose ni")
	if line := fieldLine(t, d); !strings.Contains(line, `text="ni"`) || !strings.Contains(line, "marked=0,2") {
		t.Fatalf("%q", line)
	}
	if got := eventLines(d, "input "); len(got) != 0 {
		t.Fatalf("a composition in progress was sent: %q", got)
	}
	if _, drawn := glyphRun(t, drawLines(t, d), "ni"); !drawn {
		t.Fatal("the composition is not drawn")
	}
	d.do("commit-compose")
	waitForm(t, d, "name=ni city=")
	// A composition that is cancelled leaves the text as it was.
	d.do("compose xx")
	d.do("cancel-compose")
	if line := fieldLine(t, d); !strings.Contains(line, `text="ni"`) || !strings.Contains(line, "marked=none") {
		t.Fatalf("%q", line)
	}
	if got := eventLines(d, "input "); len(got) != 1 {
		t.Fatalf("got %q", got)
	}
}

// A click in the composer takes the keyboard back, and a composition in progress in the field is committed first.
func TestClickingTheComposerTakesTheKeyboardBackFromAField(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	d.do("click " + formWidget + " " + formNode(t, d, abi.KindField, 0))
	d.do("compose z")
	d.do("click-composer 342 14")
	if got := d.query("field"); len(got) != 0 {
		t.Fatalf("the field still has the keyboard: %q", got)
	}
	waitForm(t, d, "name=Adaz city=")
	d.do("type hi")
	if line := d.query("composer")[0]; !strings.Contains(line, `text="hi"`) {
		t.Fatalf("the typed text did not go to the composer: %q", line)
	}
}

// A select opens a list of its options under it, a click on an option sends the choice and closes the list, and the
// widget's next tree shows it.
func TestASelectOpensItsOptionsAndAChoiceReachesTheWidget(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	sel := formNode(t, d, abi.KindSelect, 0)
	d.do("click " + formWidget + " " + sel)
	if got := strings.Join(d.query("menu"), "|"); got != `0 "Light" selected=true|1 "Dark" selected=false|2 "Auto" selected=false` {
		t.Fatalf("menu %q", got)
	}
	lines := drawLines(t, d)
	if _, ok := glyphRun(t, lines, "Auto"); !ok {
		t.Fatalf("the open list is not drawn:\n%s", strings.Join(lines, "\n"))
	}
	d.do("pick 1")
	waitForm(t, d, "theme=Dark events=1 last=4:s")
	if got := d.query("menu"); len(got) != 0 {
		t.Fatalf("the list stayed open: %q", got)
	}
	if got := eventLines(d, "choose "); len(got) != 1 || got[0] != `choose widget=form handler=3 value="Dark"` {
		t.Fatalf("choices %q", got)
	}
	if _, ok := glyphRun(t, drawLines(t, d), "Auto"); ok {
		t.Fatal("the closed list is still drawn")
	}

	// Choosing what the select already shows says nothing, and nor does closing the list.
	d.do("click " + formWidget + " " + sel)
	d.do("pick 1")
	d.do("click " + formWidget + " " + sel)
	if got := d.do("selector cancelOperation:"); got != "ok" {
		t.Fatal(got)
	}
	if got := d.query("menu"); len(got) != 0 {
		t.Fatalf("Escape left the list open: %q", got)
	}
	if got := eventLines(d, "choose "); len(got) != 1 {
		t.Fatalf("choices %q", got)
	}
}

// A field and an open list cost nothing while nothing happens, and closing the popover ends both without telling the
// widget anything.
func TestAFocusedFieldAndAnOpenListAreIdleAndEndWhenThePopoverCloses(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "form")
	counters := shortTemp(t) + "/c"
	_, l, d := startDriverIn(t, home, coreCountersEnv+"="+counters)
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")
	waitForm(t, d, "name=Ada city= theme=Light events=0")
	app := &idleApp{t: t, d: d, l: l}

	d.do("click " + formWidget + " " + formNode(t, d, abi.KindField, 0))
	d.do("type x")
	waitForm(t, d, "name=Adax")
	app.settle()
	before := app.snapshot()
	time.Sleep(idleWindow)
	if v := idleViolations(before, app.snapshot()); len(v) != 0 {
		t.Fatalf("a focused field is not idle: %s", strings.Join(v, "; "))
	}

	d.do("click " + formWidget + " " + formNode(t, d, abi.KindSelect, 0))
	app.settle()
	before = app.snapshot()
	time.Sleep(idleWindow)
	if v := idleViolations(before, app.snapshot()); len(v) != 0 {
		t.Fatalf("an open list is not idle: %s", strings.Join(v, "; "))
	}

	d.do("selector cancelOperation:")
	d.do("click " + formWidget + " " + formNode(t, d, abi.KindField, 0))
	d.do("key select-all")
	d.do("compose y")
	if got := d.query("field"); len(got) == 0 {
		t.Fatal("the field does not have the keyboard")
	}
	sent := len(eventLines(d, "input "))
	d.do("close-popover")
	if got := d.query("field"); len(got) != 0 {
		t.Fatalf("the field kept the keyboard in a closed popover: %q", got)
	}
	if got := len(eventLines(d, "input ")); got != sent {
		t.Fatalf("closing the popover sent the composition (%d messages, was %d)", got, sent)
	}
	d.do("open-popover")
	if line := d.query("composer")[0]; !strings.Contains(line, `text=""`) {
		t.Fatalf("the field's composition reached the composer: %s", line)
	}

	d.do("click " + formWidget + " " + formNode(t, d, abi.KindSelect, 0))
	if got := d.query("menu"); len(got) != 3 {
		t.Fatalf("the list did not open: %q", got)
	}
	choices := len(eventLines(d, "choose "))
	d.do("close-popover")
	d.do("open-popover")
	if got := d.query("menu"); len(got) != 0 {
		t.Fatalf("the list came back open: %q", got)
	}
	if got := len(eventLines(d, "choose ")); got != choices {
		t.Fatalf("closing the popover chose an option (%d messages, was %d)", got, choices)
	}
}

// An open list takes Enter even while a turn runs and the composer refuses edits, as a person's key binding does.
func TestEnterChoosesFromAnOpenListWhileATurnRuns(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "form")
	_, l, d := startDriverIn(t, home, fakeAgentEnv+"="+fakeAgent(t))
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")
	waitForm(t, d, "name=Ada city= theme=Light events=0")
	scratch := shortTemp(t)
	started, release := filepath.Join(scratch, "started"), filepath.Join(scratch, "release")
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o644) })
	if got := d.do("type signal " + started + " ; wait " + release); got != "ok" {
		t.Fatal(got)
	}
	if got := d.do("submit"); got != "ok sent" {
		t.Fatal(got)
	}
	waitFile(t, started)
	waitComposer(t, d, "state=running")
	if got := d.do("key newline"); got != "ok ignored" {
		t.Fatalf("Enter edited the composer under a running turn: %s", got)
	}

	d.do("click " + formWidget + " " + formNode(t, d, abi.KindSelect, 0))
	if got := d.do("key move-down"); got != "ok" {
		t.Fatal(got)
	}
	if got := d.do("key newline"); got != "ok" {
		t.Fatalf("Enter on an open list during a turn: %s", got)
	}
	if got := d.query("menu"); len(got) != 0 {
		t.Fatalf("Enter left the list open: %q", got)
	}
	waitForm(t, d, "theme=Dark events=1")
}

func TestALongSelectKeepsEveryOptionReachable(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	options := []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13", "14", "15", "16", "17", "18", "19"}
	tree, err := view.Finish(view.Card("Long form", view.Text(strings.Repeat("row\n", 6)), view.Select("0", options, 3, []byte("s"))))
	if err != nil {
		t.Fatal(err)
	}
	d.do(fmt.Sprintf("put-tree form %x", tree))
	sel := formNode(t, d, abi.KindSelect, 0)
	d.do("click form " + sel)
	for range 19 {
		d.do("selector moveDown:")
	}
	if _, shown := glyphRun(t, drawLines(t, d), "19"); !shown {
		t.Fatal("keyboard navigation never revealed the last option")
	}
	d.do("selector moveUp:")
	d.do("selector insertNewline:")
	waitForm(t, d, "theme=18 events=1 last=4:s")
	if got := eventLines(d, "choose "); len(got) != 1 || got[0] != `choose widget=form handler=3 value="18"` {
		t.Fatalf("choices %q", got)
	}
	if got := d.query("composer")[0]; !strings.Contains(got, `text=""`) {
		t.Fatalf("menu commands edited the composer: %s", got)
	}
}

func TestPendingFieldEditsSurviveBlurAndReopen(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "form")
	_, l, d := startDriverIn(t, home)
	pid := corePID(t, l)
	d.do("open-popover")
	waitForm(t, d, "name=Ada city= theme=Light events=0")
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGCONT) })
	name := formNode(t, d, abi.KindField, 0)
	city := formNode(t, d, abi.KindField, 1)
	d.do("click form " + name)
	d.do("type !")
	d.do("click form " + city)
	d.do("type Manila")
	d.do("close-popover")
	d.do("open-popover")
	d.do("click form " + name)
	d.do("key move-end")
	d.do("type ?")
	if line := fieldLine(t, d); !strings.Contains(line, `text="Ada!?"`) {
		t.Fatalf("refocusing lost a pending edit: %s", line)
	}
	d.do("click form " + city)
	if line := fieldLine(t, d); !strings.Contains(line, `text="Manila"`) {
		t.Fatalf("reopening lost another field's edit: %s", line)
	}
	if err := syscall.Kill(pid, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	waitForm(t, d, "name=Ada!? city=Manila theme=Light events=3")
}

// A field value that still contains a line break or a tab is drawn as one line of spaces before anyone focuses it,
// and so is a placeholder. The shell contract is the same conversion an edit applies.
func TestAnUnfocusedFieldDrawsBreaksAndTabsAsSpaces(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	tree, err := view.Finish(view.Card("Form",
		view.Field("Ada\nLovelace", "Name", 1, []byte("n")),
		view.Field("", "City\tname", 2, []byte("c")),
	))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.do(fmt.Sprintf("put-tree form %x", tree)); got != "ok stored" && got != "ok unchanged" {
		t.Fatal(got)
	}
	lines := drawLines(t, d)
	if _, ok := glyphRun(t, lines, "Ada Lovelace"); !ok {
		t.Fatalf("the unfocused field did not draw the line break as a space:\n%s", strings.Join(lines, "\n"))
	}
	if _, ok := glyphRun(t, lines, "Ada\nLovelace"); ok {
		t.Fatal("the unfocused field drew a raw line break")
	}
	if _, ok := glyphRun(t, lines, "City name"); !ok {
		t.Fatalf("the placeholder did not draw the tab as a space:\n%s", strings.Join(lines, "\n"))
	}
	if _, ok := glyphRun(t, lines, "City\tname"); ok {
		t.Fatal("the placeholder drew a raw tab")
	}
}

// After a long value scrolls to keep the caret visible, blurring the field shows the start of that value again.
func TestABlurredFieldDrawsALongValueFromTheStart(t *testing.T) {
	t.Parallel()
	d, _ := startForm(t)
	name := formNode(t, d, abi.KindField, 0)
	city := formNode(t, d, abi.KindField, 1)
	long := strings.Repeat("w", 60)
	d.do("click form " + name)
	d.do("key select-all")
	d.do("type " + long)
	waitForm(t, d, "name="+long+" ")
	focused := drawLines(t, d)
	typed, ok := glyphRun(t, focused, long)
	placeholder, placeholderOK := glyphRun(t, focused, "City")
	if !ok || !placeholderOK {
		t.Fatalf("focused draw is missing the value or the placeholder:\n%s", strings.Join(focused, "\n"))
	}
	if typed.x >= placeholder.x {
		t.Fatalf("the focused value did not scroll: value x=%v placeholder x=%v", typed.x, placeholder.x)
	}
	d.do("click form " + city)
	blurred := drawLines(t, d)
	typed, ok = glyphRun(t, blurred, long)
	placeholder, placeholderOK = glyphRun(t, blurred, "City")
	if !ok || !placeholderOK {
		t.Fatalf("blurred draw is missing the value or the focused placeholder:\n%s", strings.Join(blurred, "\n"))
	}
	if typed.x != placeholder.x {
		t.Fatalf("the blurred value stays scrolled: value x=%v placeholder x=%v", typed.x, placeholder.x)
	}
}

func TestMovingASelectClosesItsPaintedMenu(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "form")
	installFixture(t, home, "counter")
	_, l, d := startDriverIn(t, home)
	pid := corePID(t, l)
	d.do("open-popover")
	waitForm(t, d, "name=Ada city= theme=Light events=0")
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGCONT) })
	above := func(text string) {
		t.Helper()
		tree, err := view.Finish(view.Column(view.Text(text)))
		if err != nil {
			t.Fatal(err)
		}
		d.do(fmt.Sprintf("put-tree counter %x", tree))
	}
	above("above")
	d.do("click form " + formNode(t, d, abi.KindSelect, 0))
	if _, shown := glyphRun(t, drawLines(t, d), "Auto"); !shown {
		t.Fatal("the menu never opened")
	}
	above("above\nabove\nabove")
	if got := d.query("menu"); len(got) != 0 {
		t.Fatalf("a moved menu stayed open: %q", got)
	}
	if _, shown := glyphRun(t, drawLines(t, d), "Auto"); shown {
		t.Fatal("a dismissed menu was painted in the new frame")
	}
}
