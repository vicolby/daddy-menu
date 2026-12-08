package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Issues 107 and 108 require disjoint flow/icon boxes and enough card width
// for the 24-point target plus its two 6-point insets. A progress row across
// the card and a long row sibling independently challenge those contracts.
func TestUntitledRefreshCardsKeepFlowClearAndContainTheirIcon(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "untitledrefresh")
	_, _, d := startDriverIn(t, home)
	d.do("open-popover")
	deadline := time.Now().Add(hangGuard())
	for textWithPrefix(t, d, "untitledrefresh", "presses") == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	lines := drawLines(t, d)
	if evidence := os.Getenv("DM_LIVE_EVIDENCE"); evidence != "" {
		if err := os.WriteFile(filepath.Join(evidence, "untitled-refresh-draw-list.txt"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var cards, tracks []paintedRect
	var icons []paintedGlyph
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) > 4 && f[0] == "glyphs" && f[4] == "Icon" {
			v := floats(t, f[1:4])
			icons = append(icons, paintedGlyph{x: v[0], baseline: v[1], width: v[2]})
		}
		if len(f) != 6 || f[0] != "quad" {
			continue
		}
		v := floats(t, f[1:5])
		r := paintedRect{v[0], v[1], v[2], v[3]}
		if f[5] == "Card" {
			cards = append(cards, r)
		}
		if f[5] == "Progress_Track" {
			tracks = append(tracks, r)
		}
	}
	// The composer also paints a card. Select widget cards by the visible
	// refresh glyph they contain rather than by their draw-list position.
	var refreshCards []paintedRect
	for _, card := range cards {
		for _, icon := range icons {
			if icon.x >= card.x && icon.x+icon.width <= card.x+card.w && icon.baseline >= card.y && icon.baseline <= card.y+card.h {
				refreshCards = append(refreshCards, card)
				break
			}
		}
	}
	cards = refreshCards
	if len(cards) != 2 || len(tracks) != 1 {
		t.Fatalf("missing fixture cards or first flow row:\n%s", strings.Join(lines, "\n"))
	}
	if tracks[0].y < cards[0].y+iconBoxInset+iconBoxSize {
		t.Fatalf("first flow row %+v overlaps the corner icon in card %+v", tracks[0], cards[0])
	}
	if cards[1].w < 2*iconBoxInset+iconBoxSize {
		t.Fatalf("squeezed card %+v cannot contain its icon and insets", cards[1])
	}
	node := iconButtonNode(t, d, "untitledrefresh")
	target := "untitledrefresh " + strconv.FormatUint(node.Key, 10)
	if got := d.do("click " + target); got != "ok" {
		t.Fatal(got)
	}
	deadline = time.Now().Add(hangGuard())
	for time.Now().Before(deadline) {
		if textWithPrefix(t, d, "untitledrefresh", "presses") == "presses=1" {
			t.Logf("first flow row y=%v, icon bottom=%v; squeezed card width=%v; refresh returned presses=1", tracks[0].y, cards[0].y+iconBoxInset+iconBoxSize, cards[1].w)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("untitled refresh did not receive its handler and payload")
}

func TestLiveUntitledRefreshCardsAppearance(t *testing.T) {
	t.Parallel()
	if os.Getenv("DM_NATIVE_UI_TEST") != "1" {
		t.Skip("set DM_NATIVE_UI_TEST=1 for the native popover")
	}
	evidence := os.Getenv("DM_LIVE_EVIDENCE")
	if evidence == "" {
		t.Fatal("DM_LIVE_EVIDENCE must name an evidence directory")
	}
	home := shortTemp(t)
	installFixture(t, home, "untitledrefresh")
	cmd, l := startShell(t, binaries(t), "HOME="+home)
	l.waitFor(`^core: popover visible=false$`)
	for _, args := range [][]string{{"open"}, {"capture", filepath.Join(evidence, "untitled-refresh.png")}, {"close"}} {
		out, err := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("native popover %v: %v\n%s", args, err, out)
		}
	}
	cmd.Process.Kill()
	l.waitEnd(hangGuard())
	if err := os.WriteFile(filepath.Join(evidence, "untitled-refresh-native-log.txt"), []byte(strings.Join(l.seen, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
