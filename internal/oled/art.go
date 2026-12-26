package oled

import (
	"bytes"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"math"
)

// CoverSize is the square album art drawn full-height on the 128×100 panel
// (14 px gutter left and right).
const CoverSize = 100

// DitherCover decodes a JPEG or PNG, center-crops to a square, scales to
// CoverSize, and Floyd–Steinberg dithers to the panel's 16 grey levels (0..15).
func DitherCover(src []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	sq := squareGray(img)
	small := scaleGray(sq, CoverSize, CoverSize)
	return dither16(small), nil
}

func squareGray(src image.Image) *image.Gray {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	side := w
	if h < side {
		side = h
	}
	x0 := b.Min.X + (w-side)/2
	y0 := b.Min.Y + (h-side)/2
	out := image.NewGray(image.Rect(0, 0, side, side))
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			r, g, bl, _ := src.At(x0+x, y0+y).RGBA()
			y8 := (uint32(r)*299 + uint32(g)*587 + uint32(bl)*114 + 500) / 1000
			out.SetGray(x, y, color.Gray{Y: uint8(y8 >> 8)})
		}
	}
	return out
}

func scaleGray(src *image.Gray, nw, nh int) *image.Gray {
	b := src.Bounds()
	ow, oh := b.Dx(), b.Dy()
	out := image.NewGray(image.Rect(0, 0, nw, nh))
	if ow == 0 || oh == 0 {
		return out
	}
	for y := 0; y < nh; y++ {
		sy := (float64(y)+0.5)*float64(oh)/float64(nh) - 0.5
		y0 := int(math.Floor(sy))
		y1 := y0 + 1
		fy := sy - float64(y0)
		if y0 < 0 {
			y0, y1, fy = 0, 0, 0
		}
		if y1 >= oh {
			y1 = oh - 1
		}
		if y0 >= oh {
			y0 = oh - 1
		}
		for x := 0; x < nw; x++ {
			sx := (float64(x)+0.5)*float64(ow)/float64(nw) - 0.5
			x0 := int(math.Floor(sx))
			x1 := x0 + 1
			fx := sx - float64(x0)
			if x0 < 0 {
				x0, x1, fx = 0, 0, 0
			}
			if x1 >= ow {
				x1 = ow - 1
			}
			if x0 >= ow {
				x0 = ow - 1
			}
			v00 := float64(src.GrayAt(b.Min.X+x0, b.Min.Y+y0).Y)
			v10 := float64(src.GrayAt(b.Min.X+x1, b.Min.Y+y0).Y)
			v01 := float64(src.GrayAt(b.Min.X+x0, b.Min.Y+y1).Y)
			v11 := float64(src.GrayAt(b.Min.X+x1, b.Min.Y+y1).Y)
			v := v00*(1-fx)*(1-fy) + v10*fx*(1-fy) + v01*(1-fx)*fy + v11*fx*fy
			out.SetGray(x, y, color.Gray{Y: uint8(v + 0.5)})
		}
	}
	return out
}

func dither16(src *image.Gray) []byte {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	work := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			work[y*w+x] = float64(src.GrayAt(b.Min.X+x, b.Min.Y+y).Y)
		}
	}
	out := make([]byte, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			old := work[i]
			if old < 0 {
				old = 0
			}
			if old > 255 {
				old = 255
			}
			q := math.Round(old / 17)
			if q < 0 {
				q = 0
			}
			if q > 15 {
				q = 15
			}
			out[i] = byte(q)
			errn := old - q*17
			diffuse := func(xx, yy int, wgt float64) {
				if xx < 0 || xx >= w || yy < 0 || yy >= h {
					return
				}
				work[yy*w+xx] += errn * wgt
			}
			diffuse(x+1, y, 7.0/16)
			diffuse(x-1, y+1, 3.0/16)
			diffuse(x, y+1, 5.0/16)
			diffuse(x+1, y+1, 1.0/16)
		}
	}
	return out
}

func (c canvas) blit(x0, y0, w, h int, pix []byte) {
	if w <= 0 || h <= 0 {
		return
	}
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			i := row + x
			if i >= len(pix) {
				return
			}
			c.px(x0+x, y0+y, int(pix[i]))
		}
	}
}
