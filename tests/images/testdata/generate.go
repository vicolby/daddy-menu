//go:build ignore

// generate writes the fixtures of the shell's image tests: go run generate.go, in this directory.
// The pictures are flat colors and exact shapes, so a test can name the pixel a decoder must produce.
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
)

func write(name string, data []byte) {
	if err := os.WriteFile(name, data, 0o644); err != nil {
		panic(err)
	}
}

func encodePNG(img image.Image) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func fill(w, h int, at func(x, y int) color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, at(x, y))
		}
	}
	return img
}

func orientedJPEG(w, h int, orientation byte) []byte {
	img := fill(w, h, func(x, y int) color.Color {
		colors := [4]color.NRGBA{{255, 0, 0, 255}, {0, 200, 0, 255}, {0, 0, 255, 255}, {255, 255, 0, 255}}
		return colors[(y/(h/2))*2+x/(w/2)]
	})
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 95}); err != nil {
		panic(err)
	}
	exif := []byte{
		0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0,
		'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0,
		0x12, 1, 3, 0, 1, 0, 0, 0, orientation, 0, 0, 0,
		0, 0, 0, 0,
	}
	result := append([]byte{}, encoded.Bytes()[:2]...)
	result = append(result, exif...)
	return append(result, encoded.Bytes()[2:]...)
}

func main() {
	red := color.NRGBA{255, 0, 0, 255}
	blue := color.NRGBA{0, 0, 255, 255}
	clear := color.NRGBA{}

	// logo.png is 24 by 12: red on the left half, blue on the right, and a transparent bottom row.
	write("logo.png", encodePNG(fill(24, 12, func(x, y int) color.Color {
		switch {
		case y == 11:
			return clear
		case x < 12:
			return red
		}
		return blue
	})))

	// half.png is 4 by 4 and half transparent: a 50% red pixel premultiplies to 128, 0, 0.
	write("half.png", encodePNG(fill(4, 4, func(x, y int) color.Color { return color.NRGBA{255, 0, 0, 128} })))

	// photo.jpg is 16 by 16 and solid green, which JPEG keeps to within a few levels.
	var j bytes.Buffer
	if err := jpeg.Encode(&j, fill(16, 16, func(x, y int) color.Color { return color.NRGBA{0, 200, 0, 255} }), &jpeg.Options{Quality: 95}); err != nil {
		panic(err)
	}
	write("photo.jpg", j.Bytes())
	for orientation := byte(1); orientation <= 8; orientation++ {
		write(fmt.Sprintf("orientation-%d.jpg", orientation), orientedJPEG(64, 32, orientation))
	}
	write("portrait.jpg", orientedJPEG(800, 600, 6))

	// wide.png is 1000 by 500, over the stored side, so a decoder scales it down to 512 by 256.
	write("wide.png", encodePNG(fill(1000, 500, func(x, y int) color.Color { return red })))

	// huge.png is 2000 by 2000: a few KiB on the wire and 16 MB decoded, which no decoder may be made to hold.
	write("huge.png", encodePNG(fill(2000, 2000, func(x, y int) color.Color { return blue })))

	// corrupt.png starts as a PNG and is cut inside its image data.
	whole := encodePNG(fill(24, 12, func(x, y int) color.Color { return red }))
	write("corrupt.png", whole[:len(whole)/2])

	// not-an-image.bin has no format's signature.
	write("not-an-image.bin", []byte("this is not a picture"))

	// kit-source.png is the picture of the kit's image reference scenes: 64 by 48, a blue ground, a yellow disc with
	// an antialiased edge, and a red left edge, so fit, crop, and mask each show.
	ground := color.NRGBA{40, 90, 200, 255}
	disc := color.NRGBA{250, 200, 40, 255}
	write("kit-source.png", encodePNG(fill(64, 48, func(x, y int) color.Color {
		if x < 6 {
			return color.NRGBA{220, 60, 60, 255}
		}
		// Each pixel is the mean of 8 by 8 samples, so the disc's edge blends into the ground.
		covered := 0
		for sy := 0; sy < 8; sy++ {
			for sx := 0; sx < 8; sx++ {
				dx, dy := float64(x)+(float64(sx)+0.5)/8-32, float64(y)+(float64(sy)+0.5)/8-24
				if dx*dx+dy*dy <= 14*14 {
					covered++
				}
			}
		}
		mix := func(a, b uint8) uint8 { return uint8((int(a)*(64-covered) + int(b)*covered + 32) / 64) }
		return color.NRGBA{mix(ground.R, disc.R), mix(ground.G, disc.G), mix(ground.B, disc.B), 255}
	})))
}
