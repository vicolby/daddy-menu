package e2e_test

import (
	"strings"
	"testing"
	"time"
)

const (
	tableRowPadding = 5 // tokens.TABLE_ROW_PADDING_Y
	tableSeparator  = 1 // tokens.TABLE_SEPARATOR
	tableColumnGap  = 8 // tokens.TABLE_COLUMN_GAP
)

// A widget's table is laid out and painted through the real shell, core, and Wasm module: columns share the card's
// width, text follows its column's alignment and truncation, the header is set in the title style, and a hairline in the
// card border color sits on the top edge of every row but the first.
func TestTableLaysOutColumnsAndSeparatesRows(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "tablecard")
	_, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")
	var lines []string
	for deadline := time.Now().Add(hangGuard()); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if lines = drawLines(t, d); strings.Contains(strings.Join(lines, "\n"), `"Seats"`) {
			break
		}
	}

	card := cardRect(t, lines, "Plans")
	inner := card.w - 2*cardPadding
	left := card.x + cardPadding

	plan, _ := glyphRun(t, lines, "Plan")
	seats, _ := glyphRun(t, lines, "Seats")
	state, _ := glyphRun(t, lines, "State")
	if plan.style != "Title" || seats.style != "Title" || state.style != "Title" {
		t.Fatalf("header styles %s %s %s, want Title", plan.style, seats.style, state.style)
	}
	if plan.x != left {
		t.Fatalf("first column starts at %v, want %v", plan.x, left)
	}

	// The second column is fixed at 56 wide, and the two flexible columns share the rest 2:1. Positions are float32 in the shell.
	flex := inner - 56 - 2*tableColumnGap
	secondLeft := left + flex*2/3 + tableColumnGap
	thirdLeft := secondLeft + 56 + tableColumnGap
	if want := secondLeft + 56 - seats.width; !near(seats.x, want) {
		t.Fatalf("Seats is at x %v, want %v: end aligned in the fixed column", seats.x, want)
	}
	if want := thirdLeft + (flex/3-state.width)/2; !near(state.x, want) {
		t.Fatalf("State is at x %v, want %v: centered in the last column", state.x, want)
	}
	if twelve, ok := glyphRun(t, lines, "12"); !ok || !near(twelve.x+twelve.width, seats.x+seats.width) {
		t.Fatalf("12 is %+v, want its right edge on Seats' %v", twelve, seats.x+seats.width)
	}
	solo, _ := glyphRun(t, lines, "Solo")
	if solo.x != left || solo.style != "Body" {
		t.Fatalf("Solo %+v, want x %v in the body style", solo, left)
	}

	truncated := false
	for _, l := range lines {
		if strings.HasPrefix(l, "glyphs ") && strings.Contains(l, "ellipsis=true") && strings.Contains(l, `"A team workspace`) {
			truncated = true
		}
	}
	if !truncated {
		t.Fatalf("the long name is not cut with an ellipsis:\n%s", strings.Join(lines, "\n"))
	}

	var separators []paintedRect
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) == 6 && f[0] == "quad" && f[5] == "Card_Border" {
			separators = append(separators, paintedRect{floats(t, f[1:5])[0], floats(t, f[1:5])[1], floats(t, f[1:5])[2], floats(t, f[1:5])[3]})
		}
	}
	if len(separators) != 2 {
		t.Fatalf("%d separators, want 2 for 3 rows:\n%s", len(separators), strings.Join(lines, "\n"))
	}
	for _, s := range separators {
		if s.x != left || s.w != inner || s.h != tableSeparator {
			t.Fatalf("separator %+v, want x %v, w %v, h %v", s, left, inner, float64(tableSeparator))
		}
	}
	// Rows are as tall as their cells plus the padding above and below, so the first separator is the header's height down.
	firstRowTop := plan.baseline - driverAscent - tableRowPadding
	if separators[0].y <= firstRowTop || separators[1].y <= separators[0].y {
		t.Fatalf("separators %+v are not below the header at %v", separators, firstRowTop)
	}
}

func near(a, b float64) bool { return a-b < 0.01 && b-a < 0.01 }
