package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// installExistingRefreshCard recreates the pre-change control from the author's
// screenshot using the public SDK. The expected replacement comes from the
// requested user behavior, rather than from the new IconButton implementation.
func installExistingRefreshCard(t *testing.T, home string) {
	t.Helper()
	installFixture(t, home, "refreshcard")
	path := filepath.Join(home, ".daddy-menu", "extensions", "refreshcard", "view", "main.go")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	source = []byte(strings.ReplaceAll(string(source), `view.IconButton(abi.IconRefresh, "Refresh", 1, []byte("r"))`, `view.Button("Refresh", 1, []byte("r"))`))
	source = []byte(strings.ReplaceAll(string(source), `ev.Handler == 1`, `ev.Handler == 1 && string(ev.Payload) == "r"`))
	if err := os.WriteFile(path, source, 0o644); err != nil {
		t.Fatal(err)
	}
}

// An existing usage card must lose its full-width text button and gain the
// requested secondary-colored refresh icon. This rejects a capability-only change.
func TestExistingRefreshControlBecomesCardCornerIcon(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installExistingRefreshCard(t, home)
	_, _, d := startDriverIn(t, home)
	d.do("open-popover")
	waitText(t, d, "presses=0")
	lines := drawLines(t, d)
	if evidence := os.Getenv("DM_LIVE_EVIDENCE"); evidence != "" {
		if err := os.WriteFile(filepath.Join(evidence, "existing-refresh-draw-list.txt"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, visible := glyphRun(t, lines, "Refresh"); visible {
		t.Errorf("the existing card still paints the full-width Refresh text button:\n%s", strings.Join(lines, "\n"))
	}
	if glyph, ok := glyphRun(t, lines, refreshGlyph); !ok || glyph.fill != "Text_Secondary" {
		t.Errorf("the existing card has no secondary refresh icon: found=%t glyph=%+v", ok, glyph)
	} else {
		card := cardRect(t, lines, "Claude usage")
		if want := card.x + card.w - iconBoxInset - iconBoxSize + (iconBoxSize-glyph.width)/2; glyph.x != want {
			t.Errorf("refresh icon x=%v, want card corner x=%v", glyph.x, want)
		}
		if glyph.baseline <= card.y+iconBoxInset || glyph.baseline >= card.y+iconBoxInset+iconBoxSize {
			t.Errorf("refresh icon baseline=%v outside card corner", glyph.baseline)
		}
	}
	if t.Failed() {
		return
	}
	node := iconButtonNode(t, d, "refreshcard")
	target := "refreshcard " + strconv.FormatUint(node.Key, 10)
	fullLayouts := counterOf(t, d, "full_layouts")
	d.do("pointer-down " + target)
	if got := d.do("pointer-up " + target); got != "ok" {
		t.Fatal(got)
	}
	// The fixture increments only when the original handler and payload arrive.
	waitText(t, d, "presses=1")
	if got := counterOf(t, d, "full_layouts"); got != fullLayouts {
		t.Fatalf("refresh laid out the whole widget: %d -> %d", fullLayouts, got)
	}
}

// Captures the real native popover for the newly authored and existing controls.
// This uses only a disposable HOME and never changes the desktop appearance.
func TestLiveRefreshCardAppearance(t *testing.T) {
	t.Parallel()
	if os.Getenv("DM_NATIVE_UI_TEST") != "1" {
		t.Skip("set DM_NATIVE_UI_TEST=1 for the real native popover")
	}
	evidence := os.Getenv("DM_LIVE_EVIDENCE")
	if evidence == "" {
		t.Fatal("DM_LIVE_EVIDENCE must name an evidence directory")
	}
	for _, existing := range []bool{false, true} {
		name := "refresh-icon"
		if existing {
			name = "existing-refresh"
		}
		t.Run(name, func(t *testing.T) {
			home := shortTemp(t)
			if existing {
				installExistingRefreshCard(t, home)
			} else {
				installFixture(t, home, "refreshcard")
			}
			cmd, l := startShell(t, binaries(t), "HOME="+home)
			l.waitFor(`^core: popover visible=false$`)
			popover := func(args ...string) {
				t.Helper()
				out, err := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
				if err != nil {
					t.Fatalf("native popover %v: %v\n%s", args, err, out)
				}
			}
			popover("open")
			l.waitFor(`^core: popover visible=true$`)
			popover("capture", filepath.Join(evidence, name+".png"))
			if !existing && os.Getenv("DM_REFRESH_CLICK_X") != "" {
				popover("click", os.Getenv("DM_REFRESH_CLICK_X"), os.Getenv("DM_REFRESH_CLICK_Y"))
				l.waitFor(`^core: input refreshcard handler=1`)
				popover("capture", filepath.Join(evidence, "refresh-icon-after-click.png"))
			}
			popover("close")
			cmd.Process.Kill()
			l.waitEnd(hangGuard())
			if err := os.WriteFile(filepath.Join(evidence, name+"-native-log.txt"), []byte(strings.Join(l.seen, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	}
}
