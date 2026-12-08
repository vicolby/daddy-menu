package e2e_test

import (
	"strconv"
	"strings"
	"testing"
)

// A stationary caret belongs to the visual row the user clicked, including when an
// edit is rejected. The fixed 7-point advance gives 46 characters on the first
// row of the 360-point driver. A downstream jump would paint at (18, 27).
func TestComposerStationaryEditsKeepTheClickedWrapRow(t *testing.T) {
	t.Parallel()
	for _, edit := range []struct {
		name, command   string
		size, remaining int
	}{
		{"forward-delete", "selector deleteForward:", 100, 99},
		{"rejected-paste", "paste \"z\"", 65536, 65536},
		{"rejected-composition", "compose z", 65536, 65536},
	} {
		t.Run(edit.name, func(t *testing.T) {
			d := startComposer(t)
			d.do("paste " + strconv.Quote(strings.Repeat("x", edit.size)))
			d.do("scroll-composer -100000")
			if reply := d.do("click-composer 342 14"); reply != "ok" {
				t.Fatal(reply)
			}
			if line := composerLine(d); !strings.Contains(line, "caret=46 selection=46,46") {
				t.Fatal("click did not reach the first row's end")
			}
			if reply := d.do(edit.command); reply != "ok" {
				t.Fatal(reply)
			}
			line := composerLine(d)
			if !strings.Contains(line, "text="+strconv.Quote(strings.Repeat("x", edit.remaining))) ||
				!strings.Contains(line, "caret=46 selection=46,46 marked=none") {
				t.Fatal("stationary edit changed the request or caret unexpectedly")
			}
			frame := fullFrame(t, d)
			if !strings.Contains(frame, "quad 340 14 1 13 Text\n") {
				t.Fatalf("caret jumped off the clicked row:\n%s", frame)
			}
			t.Logf("%s: caret remains at byte 46, painted at (340,14); request length %d", edit.name, edit.remaining)
			d.do("selector moveToBeginningOfLine:")
			if line := composerLine(d); !strings.Contains(line, "caret=0 selection=0,0") {
				t.Fatal("line navigation disagrees with the painted caret")
			}
		})
	}
}

func TestComposerUpCrossesShortWrappedRowsAndTheScrollEdge(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	d.do("paste " + strconv.Quote(strings.Repeat("a", 40)+" "+strings.Repeat("b", 10)+" "+strings.Repeat("c", 40)))
	for _, caret := range []string{"52", "40"} {
		d.do("selector moveUp:")
		if line := composerLine(d); !strings.Contains(line, "caret="+caret+" selection="+caret+","+caret) {
			t.Fatalf("Up got stuck at a short wrapped row: %s", line)
		}
	}
	d.do("key select-all")
	d.do("paste " + strconv.Quote(strings.Repeat("x", 4000)))
	d.do("selector moveToBeginningOfLine:")
	// The caret starts on row 86 and remains at column zero as Up passes the
	// viewport's top edge. Each row holds 46 characters in this fixed measurer.
	for row := 85; row >= 79; row-- {
		d.do("selector moveUp:")
		caret := strconv.Itoa(row * 46)
		if line := composerLine(d); !strings.Contains(line, "caret="+caret+" selection="+caret+","+caret) {
			t.Fatalf("Up stopped at the scroll edge on row %d: %s", row, line)
		}
	}
	t.Log("Up traversed both short wrapped rows and the scrolled viewport's first visible row")
}
