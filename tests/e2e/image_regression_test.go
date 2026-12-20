package e2e_test

import (
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func imageEvidence(t *testing.T, name, text string) {
	t.Helper()
	if dir := os.Getenv("DM_LIVE_EVIDENCE"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func imageFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../images/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func putImageTree(t *testing.T, d *driver, root view.Node) string {
	t.Helper()
	b, err := view.Finish(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.do("put-tree image " + hex.EncodeToString(b)); got != "ok stored" {
		t.Fatal(got)
	}
	return fullFrame(t, d)
}

// The SDK contract gives an image its requested box, proportionally constrained
// by its parent. A 40-point previous frame must never cap an 80-point update.
func TestImageLiveResizeAcrossContainers(t *testing.T) {
	t.Parallel()
	_, _, d := startDriver(t)
	d.do("open-popover")
	data := imageFixture(t, "logo.png")
	var evidence strings.Builder
	for _, parent := range []string{"box", "column", "card", "row"} {
		for _, size := range []uint32{40, 80, 20, 80} {
			n := view.Image("Logo", data, size, size, abi.FitContain, abi.MaskNone)
			switch parent {
			case "box":
				n = view.Box(n)
			case "column":
				n = view.Column(n)
			case "card":
				n = view.Card("Resize", n)
			case "row":
				n = view.Row(n)
			}
			frame := putImageTree(t, d, n)
			images := imageLines(t, strings.Split(frame, "\n"))
			if len(images) != 1 || images[0].box.w != float64(size) || images[0].box.h != float64(size) {
				t.Fatalf("%s %d: %+v", parent, size, images)
			}
			fmt.Fprintf(&evidence, "%s requested=%dx%d actual=%+v\n", parent, size, size, images[0])
		}
	}
	frame := putImageTree(t, d, view.Row(
		view.Image("Neighbor", data, 256, 128, abi.FitContain, abi.MaskNone),
		view.Image("Constrained", data, 256, 128, abi.FitContain, abi.MaskNone),
	))
	images := imageLines(t, strings.Split(frame, "\n"))
	if len(images) != 2 {
		t.Fatalf("narrow parent did not proportionally shrink image: %+v", images)
	}
	for _, image := range images {
		if image.box.w <= 0 || image.box.w >= 256 || image.box.h != image.box.w/2 || image.box.x+image.box.w > 360 {
			t.Fatalf("narrow parent did not proportionally shrink image: %+v", image)
		}
		fmt.Fprintf(&evidence, "narrow row requested=256x128 actual=%+v\n", image)
	}
	imageEvidence(t, "image-live-resize", evidence.String())
}

// The published image contract permits PNG and JPEG and draws a placeholder for
// unsupported, corrupt, or oversized sources. An image with no bytes is rejected.
// EXIF 5-8 swap display axes.
func TestImageLiveOrientationAndRejectedSources(t *testing.T) {
	t.Parallel()
	_, _, d := startDriver(t)
	d.do("open-popover")
	var evidence strings.Builder
	for orientation := 1; orientation <= 8; orientation++ {
		data := imageFixture(t, fmt.Sprintf("orientation-%d.jpg", orientation))
		for _, fit := range []abi.ImageFit{abi.FitContain, abi.FitCover, abi.FitFill} {
			frame := putImageTree(t, d, view.Image("Portrait", data, 48, 48, fit, abi.MaskNone))
			images := imageLines(t, strings.Split(frame, "\n"))
			want := "64x32"
			if orientation >= 5 {
				want = "32x64"
			}
			if len(images) != 1 || images[0].bitmap != want {
				t.Fatalf("orientation %d: %+v", orientation, images)
			}
			w, h := 48.0, 48.0
			if fit == abi.FitContain {
				if orientation < 5 {
					h = 24
				} else {
					w = 24
				}
			}
			if fit == abi.FitCover {
				if orientation < 5 {
					w = 96
				} else {
					h = 96
				}
			}
			if images[0].dest.w != w || images[0].dest.h != h {
				t.Fatalf("orientation %d fit %d: %+v", orientation, fit, images[0])
			}
			fmt.Fprintf(&evidence, "EXIF=%d fit=%d actual=%+v\n", orientation, fit, images[0])
		}
	}
	for _, file := range []string{"corrupt.png", "not-an-image.bin", "huge.png"} {
		frame := putImageTree(t, d, view.Image("Broken", imageFixture(t, file), 32, 32, abi.FitCover, abi.MaskRounded))
		if len(imageLines(t, strings.Split(frame, "\n"))) != 0 || !strings.Contains(frame, "32 32 Badge") {
			t.Fatalf("%q missing placeholder: %s", file, frame)
		}
		fmt.Fprintf(&evidence, "source=%q placeholder frame:\n%s\n", file, frame)
	}
	empty, err := view.Finish(view.Image("Broken", nil, 32, 32, abi.FitCover, abi.MaskRounded))
	if err != nil {
		t.Fatal(err)
	}
	got := d.do("put-tree empty " + hex.EncodeToString(empty))
	if !strings.HasPrefix(got, "error:") {
		t.Fatalf("empty image accepted: %s", got)
	}
	fmt.Fprintf(&evidence, "empty image: %s\n", got)
	for _, file := range []string{"invalid_image-fit_zero.bin", "invalid_image-no_size.bin", "invalid_image-wide.bin"} {
		b, err := os.ReadFile("../abi/testdata/malformed/" + file)
		if err != nil {
			t.Fatal(err)
		}
		got := d.do("put-tree invalid " + hex.EncodeToString(b))
		if !strings.HasPrefix(got, "error:") {
			t.Fatalf("invalid tree accepted: %s", got)
		}
		fmt.Fprintf(&evidence, "%s: %s\n", file, got)
	}
	imageEvidence(t, "image-live-orientation-and-failures", evidence.String())
}

// A real turn creates an image-only widget, Keep removes its New mark, then
// editing it shows Edited; Undo restores the source and clears the mark.
func TestImageOnlyWidgetLiveKeepUndoBadges(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	d := startComposerIn(t, home)
	src := fmt.Sprintf(`package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte
var logo = []byte(%q)

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Image("Logo", logo, 48, 24, abi.FitContain, abi.MaskNone))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`, string(imageFixture(t, "logo.png")))
	stage := stageExtension(t, "imageonly", src)
	ask(t, d, "copy "+stage+" imageonly")
	waitBar(t, d, "phase=pending", "imageonly")
	waitDrawn(t, d, notKeptNew)
	frame := fullFrame(t, d)
	if len(imageLines(t, strings.Split(frame, "\n"))) != 1 {
		t.Fatal(frame)
	}
	imageEvidence(t, "image-only-new", frame)
	if got := d.do("press keep"); got != "ok sent" {
		t.Fatal(got)
	}
	waitBar(t, d, "phase=closed")
	requireNotDrawn(t, d, notKeptNew)
	stage = stageExtension(t, "imageonly", src+"\n// edited\n")
	ask(t, d, "copy "+stage+" imageonly")
	waitBar(t, d, "phase=pending", "imageonly")
	waitDrawn(t, d, "Edited - not kept yet")
	imageEvidence(t, "image-only-edited", fullFrame(t, d))
	if got := d.do("press undo"); got != "ok sent" {
		t.Fatal(got)
	}
	waitBar(t, d, "phase=closed")
	requireNotDrawn(t, d, "Edited - not kept yet", notKeptNew)
	got, err := os.ReadFile(filepath.Join(workspaceOf(home), "imageonly", "view", "main.go"))
	if err != nil || string(got) != src {
		t.Fatalf("Undo did not restore image source: %v", err)
	}
	frame = fullFrame(t, d)
	if len(imageLines(t, strings.Split(frame, "\n"))) != 1 {
		t.Fatal(frame)
	}
	imageEvidence(t, "image-only-undone", frame)
}

func TestImageNativePopoverEvidence(t *testing.T) {
	t.Parallel()
	if os.Getenv("DM_NATIVE_UI_TEST") != "1" {
		t.Skip("native UI opt-in")
	}
	evidence := os.Getenv("DM_LIVE_EVIDENCE")
	if evidence == "" {
		t.Fatal("DM_LIVE_EVIDENCE must name an evidence directory")
	}
	home := shortTemp(t)
	installFixture(t, home, "imagecard")
	cmd, l := startShell(t, binaries(t), "HOME="+home)
	l.waitFor(`^core: popover visible=false$`)
	for _, args := range [][]string{{"open"}, {"capture", filepath.Join(evidence, "image-native-popover.png")}, {"close"}} {
		out, err := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("native popover %v: %v\n%s", args, err, out)
		}
		if args[0] == "open" {
			time.Sleep(300 * time.Millisecond)
		}
	}
	cmd.Process.Kill()
	l.waitEnd(hangGuard())
	imageEvidence(t, "image-native-log", strings.Join(l.seen, "\n"))
}
