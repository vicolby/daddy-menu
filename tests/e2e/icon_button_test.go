package e2e_test

import (
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// The test driver measures every code point 7 wide, ascent 10 and descent 3, so the glyph's place is exact.
const (
	iconBoxSize   = 24 // tokens.ICON_BUTTON_SIZE
	iconBoxInset  = 6  // tokens.ICON_BUTTON_INSET
	driverAdvance = 7
	driverAscent  = 10
	driverLine    = 13 // driver ascent 10 plus descent 3
	cardTimeGap   = 4  // tokens.CARD_TIME_GAP
	cardPadding   = 12 // tokens.CARD_PADDING
	refreshGlyph  = "↻"
)

type paintedRect struct{ x, y, w, h float64 }

// drawLines returns the draw list of a full repaint.
func drawLines(t *testing.T, d *driver) []string {
	t.Helper()
	d.do("redraw")
	return d.query("draw-list")
}

func floats(t *testing.T, fields []string) []float64 {
	t.Helper()
	out := make([]float64, len(fields))
	for i, f := range fields {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			t.Fatalf("%q is not a number in %v", f, fields)
		}
		out[i] = v
	}
	return out
}

// cardRect is the painted rect of the card titled title: the quad with the Card fill whose padded corner holds the title.
func cardRect(t *testing.T, lines []string, title string) paintedRect {
	t.Helper()
	run, ok := glyphRun(t, lines, title)
	if !ok {
		t.Fatalf("no title %q in the draw list:\n%s", title, strings.Join(lines, "\n"))
	}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) == 6 && f[0] == "quad" && f[5] == "Card" {
			v := floats(t, f[1:5])
			if v[0]+cardPadding == run.x && v[1]+cardPadding+driverAscent == run.baseline {
				return paintedRect{v[0], v[1], v[2], v[3]}
			}
		}
	}
	t.Fatalf("no card quad for %q in the draw list:\n%s", title, strings.Join(lines, "\n"))
	return paintedRect{}
}

type paintedGlyph struct {
	x, baseline, width float64
	style, fill        string
}

// glyphRun is the painted glyph run with text, which the draw list prints quoted.
func glyphRun(t *testing.T, lines []string, text string) (paintedGlyph, bool) {
	t.Helper()
	for _, l := range lines {
		if !strings.HasPrefix(l, "glyphs ") || !strings.Contains(l, " "+strconv.Quote(text)+" ") {
			continue
		}
		f := strings.Fields(l)
		v := floats(t, f[1:4])
		return paintedGlyph{x: v[0], baseline: v[1], width: v[2], style: f[4], fill: strings.TrimPrefix(f[len(f)-1], "fill=")}, true
	}
	return paintedGlyph{}, false
}

func iconButtonNode(t *testing.T, d *driver, widget string) abi.Node {
	t.Helper()
	raw, err := hex.DecodeString(d.query("tree-bytes " + widget)[0])
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range tree.Nodes {
		if n.Kind == abi.KindIconButton {
			return n
		}
	}
	t.Fatal("no icon button in the tree")
	return abi.Node{}
}

func waitText(t *testing.T, d *driver, want string) {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	for time.Now().Before(deadline) {
		if strings.Contains(textWithPrefix(t, d, "refreshcard", "presses"), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the card never showed %q", want)
}

// A widget's refresh icon button is painted at the top right corner of its card in the secondary color, shows a pressed
// state, and activates only on release inside, through the real shell, core, and Wasm module.
func TestRefreshIconButtonSitsAtTheCardCornerAndActivatesOnRelease(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "refreshcard")
	_, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")
	waitText(t, d, "presses=0")

	node := iconButtonNode(t, d, "refreshcard")
	var label string
	var icon uint32
	for _, p := range node.Props {
		switch p.ID {
		case abi.PropText:
			label = p.Str
		case abi.PropIcon:
			icon = p.U32
		}
	}
	if label != "Refresh" || abi.Icon(icon) != abi.IconRefresh {
		t.Fatalf("the icon button carries label %q and icon %d", label, icon)
	}

	lines := drawLines(t, d)
	card := cardRect(t, lines, "Claude usage")
	glyph, ok := glyphRun(t, lines, refreshGlyph)
	if !ok {
		t.Fatalf("the refresh glyph is not painted:\n%s", strings.Join(lines, "\n"))
	}
	boxLeft := card.x + card.w - iconBoxInset - iconBoxSize
	boxTop := card.y + max(iconBoxInset, cardPadding+(driverLine-iconBoxSize)/2.0)
	if glyph.style != "Icon" || glyph.fill != "Text_Secondary" {
		t.Fatalf("glyph style %s fill %s, want Icon in Text_Secondary", glyph.style, glyph.fill)
	}
	if glyph.width != driverAdvance {
		t.Fatalf("glyph width %v", glyph.width)
	}
	// Top right corner: centered in a box inset 6 points from the card's right edge, at least as far from its top.
	if want := boxLeft + (iconBoxSize-glyph.width)/2; glyph.x != want {
		t.Fatalf("glyph x %v, want %v (card %+v)", glyph.x, want, card)
	}
	if glyph.baseline <= boxTop || glyph.baseline >= boxTop+iconBoxSize {
		t.Fatalf("glyph baseline %v outside the box %v..%v", glyph.baseline, boxTop, boxTop+iconBoxSize)
	}
	if glyph.x+glyph.width > card.x+card.w-iconBoxInset {
		t.Fatalf("glyph leaves the corner: card %+v glyph %+v", card, glyph)
	}
	if _, drawn := glyphRun(t, lines, "Refresh"); drawn {
		t.Fatal("the accessible label is drawn")
	}
	if strings.Contains(strings.Join(lines, "\n"), " Badge\n") {
		t.Fatal("an unpressed icon button paints a plate")
	}

	target := "refreshcard " + strconv.FormatUint(node.Key, 10)
	if got := d.do("pointer-down " + target); got != "ok" {
		t.Fatal(got)
	}
	pressed := d.query("draw-list")
	if !strings.Contains(strings.Join(pressed, "\n")+"\n", " Badge\n") {
		t.Fatalf("no pressed plate:\n%s", strings.Join(pressed, "\n"))
	}
	if g, _ := glyphRun(t, pressed, refreshGlyph); g.fill != "Text" {
		t.Fatalf("pressed glyph fill %q, want Text", g.fill)
	}
	if got := textWithPrefix(t, d, "refreshcard", "presses"); !strings.HasSuffix(got, "presses=0") {
		t.Fatalf("activated on press down: %s", got)
	}
	// Releasing outside cancels.
	d.do("pointer-up-outside")
	if got := textWithPrefix(t, d, "refreshcard", "presses"); !strings.HasSuffix(got, "presses=0") {
		t.Fatalf("activated on release outside: %s", got)
	}
	if g, _ := glyphRun(t, drawLines(t, d), refreshGlyph); g.fill != "Text_Secondary" {
		t.Fatalf("glyph fill %q after cancel, want Text_Secondary", g.fill)
	}

	fullLayouts := counterOf(t, d, "full_layouts")
	d.do("pointer-down " + target)
	if got := d.do("pointer-up " + target); got != "ok" {
		t.Fatal(got)
	}
	waitText(t, d, "presses=1")
	if got := counterOf(t, d, "full_layouts"); got != fullLayouts {
		t.Fatalf("refresh laid out the whole widget: %d -> %d", fullLayouts, got)
	}
	after := drawLines(t, d)
	if g, _ := glyphRun(t, after, refreshGlyph); g.fill != "Text_Secondary" || strings.Contains(strings.Join(after, "\n"), " Badge\n") {
		t.Fatalf("the press did not clear: %+v", g)
	}
}

// A card's update time is painted in the card's top right header band, in the secondary color, immediately left of the
// refresh icon and vertically centered with it, without the word "Updated", through the real shell, core, and Wasm module.
// Pressing refresh moves it, and it stays beside the icon.
func TestCardTimeSitsLeftOfTheRefreshIconAtTheTopRight(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "refreshcard")
	_, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")
	waitText(t, d, "presses=0")

	assertBesideIcon := func(time string) {
		t.Helper()
		lines := drawLines(t, d)
		card := cardRect(t, lines, "Claude usage")
		run, ok := glyphRun(t, lines, time)
		if !ok {
			t.Fatalf("no time %q in the draw list:\n%s", time, strings.Join(lines, "\n"))
		}
		icon, ok := glyphRun(t, lines, refreshGlyph)
		if !ok {
			t.Fatal("no refresh glyph")
		}
		if run.style != "Label" || run.fill != "Text_Secondary" {
			t.Fatalf("time style %s fill %s, want Label in Text_Secondary", run.style, run.fill)
		}
		boxLeft := card.x + card.w - iconBoxInset - iconBoxSize
		if run.x+run.width != boxLeft-cardTimeGap {
			t.Fatalf("time ends at %v, want %v (the icon box starts at %v)", run.x+run.width, boxLeft-cardTimeGap, boxLeft)
		}
		if run.x+run.width >= icon.x {
			t.Fatalf("time %+v is not left of the icon %+v", run, icon)
		}
		// Vertically centered on the title's line, as the icon box is, so the header reads as one line.
		title, _ := glyphRun(t, lines, "Claude usage")
		titleMid := title.baseline - driverAscent + driverLine/2.0
		if mid := run.baseline - driverAscent + driverLine/2.0; mid != titleMid {
			t.Fatalf("time centered at y=%v, want the title's %v (card %+v run %+v title %+v)", mid, titleMid, card, run, title)
		}
		if mid := icon.baseline - driverAscent + driverLine/2.0; mid != titleMid {
			t.Fatalf("refresh glyph centered at y=%v, want the title's %v (icon %+v title %+v)", mid, titleMid, icon, title)
		}
		if title.x+title.width > run.x {
			t.Fatalf("title %+v runs into the time %+v", title, run)
		}
		for _, l := range lines {
			if strings.Contains(l, "Updated") {
				t.Fatalf("the label is drawn: %s", l)
			}
		}
	}
	assertBesideIcon("10:16")

	node := iconButtonNode(t, d, "refreshcard")
	target := "refreshcard " + strconv.FormatUint(node.Key, 10)
	for i, want := range []string{"presses=1", "presses=2"} {
		d.do("pointer-down " + target)
		if got := d.do("pointer-up " + target); got != "ok" {
			t.Fatal(got)
		}
		waitText(t, d, want)
		if i == 1 {
			assertBesideIcon("10:17")
		}
	}
}
