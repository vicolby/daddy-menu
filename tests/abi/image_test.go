package abi_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// pixel is bytes that stand for an encoded image. The decoder checks that the bytes are present and within the cap:
// whether they decode as PNG or JPEG is the shell's call, and a failure there draws the placeholder.
var pixel = []byte{0x89, 'P', 'N', 'G', 1, 2, 3}

func imageProps(t *testing.T, n abi.Node) (label string, data []byte, fit, mask, width, height uint32) {
	t.Helper()
	for _, p := range n.Props {
		switch p.ID {
		case abi.PropText:
			label = p.Str
		case abi.PropImage:
			data = p.Bytes
		case abi.PropFit:
			fit = p.U32
		case abi.PropMask:
			mask = p.U32
		case abi.PropWidth:
			width = p.U32
		case abi.PropHeight:
			height = p.U32
		}
	}
	return
}

func TestImageCarriesItsBytesSizeFitMaskAndLabel(t *testing.T) {
	tree := decode(t, finish(t, view.Card("Account",
		view.Image("Avatar of Ada", pixel, 48, 32, abi.FitCover, abi.MaskCircle),
	)))
	n := tree.Nodes[1]
	if n.Kind != abi.KindImage {
		t.Fatalf("kind %v", n.Kind)
	}
	label, data, fit, mask, width, height := imageProps(t, n)
	if label != "Avatar of Ada" || !bytes.Equal(data, pixel) || abi.ImageFit(fit) != abi.FitCover || abi.ImageMask(mask) != abi.MaskCircle || width != 48 || height != 32 {
		t.Fatalf("got label=%q data=%x fit=%d mask=%d size=%dx%d", label, data, fit, mask, width, height)
	}
}

func TestImageIsValidUnderEveryContainer(t *testing.T) {
	img := func() view.Node { return view.Image("Logo", pixel, 16, 16, abi.FitContain, abi.MaskNone) }
	for name, root := range map[string]view.Node{
		"box":    view.Box(img()),
		"row":    view.Row(img(), view.Text("Acme")),
		"column": view.Column(img()),
		"card":   view.Card("Usage", img()),
		"root":   img(),
	} {
		t.Run(name, func(t *testing.T) { decode(t, finish(t, root)) })
	}
}

func TestImageWithNoBytesIsInvalid(t *testing.T) {
	for name, data := range map[string][]byte{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			_, err := abi.Decode(finish(t, view.Image("Logo", data, 16, 16, abi.FitContain, abi.MaskNone)))
			var de *abi.DecodeError
			if !errors.As(err, &de) || de.Kind != abi.DecodeInvalidImage {
				t.Fatalf("got %v, want InvalidImage", err)
			}
		})
	}
}

func TestImageSizeCaps(t *testing.T) {
	if abi.ImageMaxBytes != 128<<10 || abi.ImageMaxSide != 256 {
		t.Fatalf("the documented caps are 128 KiB of bytes and 256 points a side, got %d and %d", abi.ImageMaxBytes, abi.ImageMaxSide)
	}
	img := func(data []byte, w, h uint32) []byte {
		return finish(t, view.Image("Logo", data, w, h, abi.FitContain, abi.MaskNone))
	}
	max := make([]byte, abi.ImageMaxBytes)
	for name, ok := range map[string]struct {
		encoded []byte
		valid   bool
	}{
		"largest bytes":    {img(max, 1, 1), true},
		"bytes over":       {img(append(max, 0), 1, 1), false},
		"largest side":     {img(pixel, abi.ImageMaxSide, abi.ImageMaxSide), true},
		"width over":       {img(pixel, abi.ImageMaxSide+1, 8), false},
		"height over":      {img(pixel, 8, abi.ImageMaxSide+1), false},
		"zero width":       {img(pixel, 0, 8), false},
		"zero height":      {img(pixel, 8, 0), false},
		"smallest visible": {img(pixel, 1, 1), true},
	} {
		_, err := abi.Decode(ok.encoded)
		var de *abi.DecodeError
		switch {
		case ok.valid && err != nil:
			t.Errorf("%s: %v", name, err)
		case !ok.valid && (!errors.As(err, &de) || de.Kind != abi.DecodeInvalidImage):
			t.Errorf("%s: got %v, want InvalidImage", name, err)
		}
	}
}

func TestImageHashCoversBytesSizeFitAndMask(t *testing.T) {
	rootHash := func(n view.Node) uint64 { return decode(t, finish(t, n)).Nodes[0].Hash }
	base := view.Image("Logo", pixel, 16, 16, abi.FitContain, abi.MaskNone)
	for name, other := range map[string]view.Node{
		"bytes":  view.Image("Logo", append([]byte{0}, pixel...), 16, 16, abi.FitContain, abi.MaskNone),
		"width":  view.Image("Logo", pixel, 17, 16, abi.FitContain, abi.MaskNone),
		"height": view.Image("Logo", pixel, 16, 17, abi.FitContain, abi.MaskNone),
		"fit":    view.Image("Logo", pixel, 16, 16, abi.FitCover, abi.MaskNone),
		"mask":   view.Image("Logo", pixel, 16, 16, abi.FitContain, abi.MaskRounded),
		"label":  view.Image("Mark", pixel, 16, 16, abi.FitContain, abi.MaskNone),
	} {
		if rootHash(base) == rootHash(other) {
			t.Errorf("%s: root hash unchanged", name)
		}
	}
}
