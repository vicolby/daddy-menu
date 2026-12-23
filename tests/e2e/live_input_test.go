package e2e_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// This test opens the real popover on the real display and presses the counter fixture's Add button with a real mouse
// click, which reaches the platform's mouseDown, the shell's hit test, the wire, the core and the Wasm view. It requires
// an unlocked desktop and Accessibility, event-posting and Screen Recording access. Run with DM_NATIVE_UI_TEST=1.
// DM_LIVE_EVIDENCE names the directory that keeps the screenshots and the log; it defaults to a temporary one that is
// removed.
func TestLiveClickPressesAKitButton(t *testing.T) {
	t.Parallel()
	requireLiveDesktop(t)
	evidence := os.Getenv("DM_LIVE_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}
	home := shortTemp(t)
	installFixture(t, home, "counter")
	cmd, l := startShell(t, binaries(t), "HOME="+home)
	l.waitFor(`^core: listening pid=(\d+)$`)
	l.waitFor(`^core: popover visible=false$`)
	drive := func(args ...string) (string, error) {
		var stderr bytes.Buffer
		driver := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...)
		driver.Stderr = &stderr
		out, err := driver.Output()
		if err != nil {
			return "", fmt.Errorf("live-popover %v: %w\n%s%s", args, err, out, stderr.Bytes())
		}
		return string(out), nil
	}
	popover := func(args ...string) string {
		t.Helper()
		out, err := drive(args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	popover("open")
	l.waitFor(`^core: popover visible=true$`)
	var width float64
	if _, err := fmt.Sscan(popover("width"), &width); err != nil {
		t.Fatalf("popover width: %v", err)
	}
	// The Add button is found where it is drawn rather than at a fixed point, so a layout change above the widget,
	// such as the composer, cannot send the click elsewhere. The counter's first tree can arrive after the popover
	// opens, and the window server can refuse to capture a window that has just been ordered in, so the capture
	// repeats until it shows the button.
	opened := filepath.Join(evidence, "opened.png")
	deadline := time.Now().Add(hangGuard())
	x, y, found := 0.0, 0.0, false
	var captureErr error
	for !found {
		if time.Now().After(deadline) {
			t.Fatalf("no Add button in the open popover; the last capture is %s, its last error %v", opened, captureErr)
		}
		if _, captureErr = drive("capture", opened); captureErr == nil {
			x, y, found = addButton(t, opened, width)
		}
	}
	popover("click", fmt.Sprint(x), fmt.Sprint(y))
	l.waitFor(`^core: input counter handler=1`)
	popover("capture", filepath.Join(evidence, "pressed.png"))

	popover("close")
	l.waitFor(`^core: popover visible=false$`)
	cmd.Process.Kill()
	l.waitEnd(hangGuard())
	if err := os.WriteFile(filepath.Join(evidence, "log.txt"), []byte(strings.Join(l.seen, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// addButton returns the center of the counter fixture's Add button, in points from the popover's top-left corner, from a
// capture of the popover, which is width points wide. Add is the first kit button down the popover's middle column, and
// it spans the card's width.
func addButton(t *testing.T, capture string, width float64) (x, y float64, found bool) {
	t.Helper()
	f, err := os.Open(capture)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	scale := float64(img.Bounds().Dx()) / width
	row, found := firstButtonRow(img, img.Bounds().Min.X+img.Bounds().Dx()/2, int(12*scale))
	return width / 2, float64(row-img.Bounds().Min.Y) / scale, found
}

// firstButtonRow returns the middle row of the first run, down column x of img, of at least minRun rows filled with a
// kit button's color in its normal or pressed state. A focus ring in the same color is thinner than minRun.
func firstButtonRow(img image.Image, x, minRun int) (int, bool) {
	isButton := func(y int) bool {
		r, g, b, _ := img.At(x, y).RGBA()
		r, g, b = r>>8, g>>8, b>>8
		return b >= 150 && b >= r+100 && b >= g+60
	}
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; {
		if !isButton(y) {
			y++
			continue
		}
		top := y
		for y < bounds.Max.Y && isButton(y) {
			y++
		}
		if y-top >= minRun {
			return (top + y) / 2, true
		}
	}
	return 0, false
}

func TestFirstButtonRowSkipsThinAccentLines(t *testing.T) {
	t.Parallel()
	img := image.NewRGBA(image.Rect(0, 0, 40, 100))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{102, 102, 102, 255}), image.Point{}, draw.Src)
	fill := func(y0, y1 int, c color.RGBA) {
		draw.Draw(img, image.Rect(0, y0, 40, y1), image.NewUniform(c), image.Point{}, draw.Src)
	}
	accent := color.RGBA{56, 112, 234, 255}
	fill(5, 7, accent)                         // a focus ring
	fill(30, 50, accent)                       // the first button
	fill(60, 80, color.RGBA{10, 69, 166, 255}) // a second button, pressed
	if y, ok := firstButtonRow(img, 20, 10); !ok || y != 40 {
		t.Fatalf("firstButtonRow = %d, %v, want 40, true", y, ok)
	}
	if _, ok := firstButtonRow(img, 20, 30); ok {
		t.Fatal("found a button taller than any drawn")
	}
}
