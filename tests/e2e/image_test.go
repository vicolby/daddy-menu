package e2e_test

import (
	"strings"
	"testing"
	"time"
)

// imageLine is one `image` line of the driver's draw list: the box, the rect the bitmap is stretched over, the mask
// radius, and the bitmap's own size in pixels.
type imageLine struct {
	box, dest paintedRect
	radius    float64
	bitmap    string
}

func imageLines(t *testing.T, lines []string) []imageLine {
	t.Helper()
	var out []imageLine
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 8 || f[0] != "image" {
			continue
		}
		box := floats(t, f[1:5])
		dest := floats(t, strings.Split(strings.TrimPrefix(f[5], "dest="), ","))
		radius := floats(t, []string{strings.TrimPrefix(f[6], "radius=")})
		out = append(out, imageLine{
			box:    paintedRect{box[0], box[1], box[2], box[3]},
			dest:   paintedRect{dest[0], dest[1], dest[2], dest[3]},
			radius: radius[0],
			bitmap: strings.TrimPrefix(f[7], "bitmap="),
		})
	}
	return out
}

// An image node's bytes are decoded by the real shell, drawn into its box with the fit and mask the widget asked for, and
// a picture that is not an image is drawn as a placeholder plate, through the real shell, core, and Wasm module.
func TestImageNodeIsDecodedByTheShellAndDrawnWithItsFitAndMask(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "imagecard")
	_, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")

	var lines []string
	var images []imageLine
	deadline := time.Now().Add(hangGuard())
	for len(images) < 2 && time.Now().Before(deadline) {
		lines = drawLines(t, d)
		images = imageLines(t, lines)
		time.Sleep(20 * time.Millisecond)
	}
	if len(images) != 2 {
		t.Fatalf("want 2 decoded images in the draw list, got %d:\n%s", len(images), strings.Join(lines, "\n"))
	}

	// The avatar: a 40 by 40 box, circular, with its 24 by 12 bitmap covering it, so the bitmap is scaled to 80 by 40 and
	// cropped evenly left and right.
	avatar := images[0]
	if avatar.box.w != 40 || avatar.box.h != 40 || avatar.radius != 20 || avatar.bitmap != "24x12" {
		t.Fatalf("avatar = %+v, want a 40 by 40 circle of a 24x12 bitmap", avatar)
	}
	if avatar.dest.w != 80 || avatar.dest.h != 40 ||
		avatar.dest.x != avatar.box.x-20 || avatar.dest.y != avatar.box.y {
		t.Fatalf("avatar dest = %+v in box %+v, want an 80 by 40 rect centered on the box", avatar.dest, avatar.box)
	}

	// The logo: a 48 by 48 box with the whole bitmap contained, so 48 by 24 centered, and no mask.
	logo := images[1]
	if logo.box.w != 48 || logo.box.h != 48 || logo.radius != 0 {
		t.Fatalf("logo = %+v, want a 48 by 48 square box", logo)
	}
	if logo.dest.w != 48 || logo.dest.h != 24 || logo.dest.x != logo.box.x || logo.dest.y != logo.box.y+12 {
		t.Fatalf("logo dest = %+v in box %+v, want 48 by 24 centered", logo.dest, logo.box)
	}
	// The avatar sits beside the name, not under it.
	name, ok := glyphRun(t, lines, "Ada")
	if !ok || name.x <= avatar.box.x+avatar.box.w {
		t.Fatalf("the name %+v is not beside the avatar %+v", name, avatar.box)
	}

	// The broken picture is a 32 by 32 plate with the badge fill, rounded, and no image behind it.
	plate := false
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) == 6 && f[0] == "quad" && f[5] == "Badge" {
			v := floats(t, f[1:5])
			plate = plate || (v[2] == 32 && v[3] == 32)
		}
	}
	if !plate {
		t.Fatalf("no 32 by 32 placeholder plate in the draw list:\n%s", strings.Join(lines, "\n"))
	}
	// A label is for assistive technology and is never painted.
	for _, label := range []string{"Ada's avatar", "Acme logo", "Broken picture"} {
		if _, drawn := glyphRun(t, lines, label); drawn {
			t.Fatalf("the label %q was painted", label)
		}
	}
}
