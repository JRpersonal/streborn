package oled

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestDitherCoverSize(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 6), G: uint8(y * 8), B: 80, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	got, err := DitherCover(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != CoverSize*CoverSize {
		t.Fatalf("len %d, want %d", len(got), CoverSize*CoverSize)
	}
	var min, max byte = 15, 0
	for _, v := range got {
		if v > 15 {
			t.Fatalf("level %d out of 0..15", v)
		}
		if v < min {
			min = v
		}
		if v > max {
			max = v
		}
	}
	if min == max {
		t.Fatal("flat dither")
	}
}
