package vision

import (
	"image"
	"image/color"
	"math"
)

// topDown is the homography of a top-down view of the board size pixels wide.
func topDown(size int) Homography {
	f := float64(size)
	return Homography{f / 3, 0, f / 2, 0, -f / 3, f / 2, 0, 0, 1}
}

// BoardView is every camera's frames warped top-down onto the board (r = 1 at size/3, the bull in
// the middle; see topDown) and laid over each other, for a person to click a dart's tip
// on. The board is the cameras' mean after frame, dimmed; on top, what changed in each camera
// between before and after is painted in that camera's colour (red, green, blue). Only the tip lies
// on the board plane, so only there do the cameras' changes meet: the tip shows white where the
// three colours add up, the barrels and flights fan out in one colour each.
func BoardView(before, after []*image.Gray, homs []Homography, size int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	inv, _ := topDown(size).Inverse() // always invertible
	tints := []color.RGBA{{255, 60, 60, 0}, {60, 255, 60, 0}, {70, 120, 255, 0}}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			p := inv.Apply(Point{float64(x) + 0.5, float64(y) + 0.5})
			var base float64
			var r, g, b float64
			seen := 0
			for c, h := range homs {
				q := h.Apply(p)
				a, okA := sample(after[c], q)
				bf, okB := sample(before[c], q)
				if !okA || !okB {
					continue
				}
				seen++
				base += a
				// Soft threshold, so sensor noise stays dark and a dart is bright
				d := math.Max(0, math.Min(1, (math.Abs(a-bf)-12)/40))
				t := tints[c%len(tints)]
				r, g, b = r+d*float64(t.R), g+d*float64(t.G), b+d*float64(t.B)
			}
			if seen > 0 {
				base = 0.45 * base / float64(seen)
			}
			i := out.PixOffset(x, y)
			out.Pix[i+0] = clamp8(base + r)
			out.Pix[i+1] = clamp8(base + g)
			out.Pix[i+2] = clamp8(base + b)
			out.Pix[i+3] = 255
		}
	}
	return out
}

// sample is img's gray at q, bilinear; false outside it.
func sample(img *image.Gray, q Point) (float64, bool) {
	x, y := q.X-0.5, q.Y-0.5
	x0, y0 := int(math.Floor(x)), int(math.Floor(y))
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if x0 < 0 || y0 < 0 || x0+1 >= w || y0+1 >= h {
		return 0, false
	}
	fx, fy := x-float64(x0), y-float64(y0)
	at := func(xx, yy int) float64 { return float64(img.Pix[yy*img.Stride+xx]) }
	top := at(x0, y0)*(1-fx) + at(x0+1, y0)*fx
	bot := at(x0, y0+1)*(1-fx) + at(x0+1, y0+1)*fx
	return top*(1-fy) + bot*fy, true
}

func clamp8(v float64) uint8 { return uint8(math.Max(0, math.Min(255, v))) }

// Straighten is one camera's frame warped top-down onto the board through its calibration h, laid
// out as BoardView's: size pixels wide, r = 1 at size/3, the bull in the middle, the 20 at the top.
// What the camera doesn't see is black.
func Straighten(frame *image.Gray, h Homography, size int) *image.Gray {
	out := image.NewGray(image.Rect(0, 0, size, size))
	inv, _ := topDown(size).Inverse() // always invertible
	toFrame := mul(h, inv)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if v, ok := sample(frame, toFrame.Apply(Point{float64(x) + 0.5, float64(y) + 0.5})); ok {
				out.Pix[y*out.Stride+x] = clamp8(math.Round(v))
			}
		}
	}
	return out
}
