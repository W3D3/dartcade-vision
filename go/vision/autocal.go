package vision

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
)

// AutoCalibrate finds the board in img (a camera's view of the empty board) given one click
// anywhere on the 20's bed, and returns the camera's calibration (board → image):
//
//  1. The bull: every radial wire and bed edge points at it, so each strong edge votes along its
//     line and the bull is where the votes pile up.
//  2. The board's view up to its rotation: along each ray from the bull the rings' edges are matched,
//     the ellipses many rays' outer edges lie on are found, and of those the one that, taken as a
//     circle round the bull and scaled, puts every ring where the image changes most (fitView).
//  3. The rotation: towards the click, then to where the beds' alternating colours line up; the
//     20's bed is dark, so a click on the light 1 or 5 is refused.
//  4. Precision: hundreds of the board's edges are fitted (Refine).
//  5. Checks: enough edges found, closely fitted, and the click on the 20's bed of the result.
//
// The board looks the same turned by a segment, so the click is all that says where the 20 is: a
// click on another dark bed (the 12 or 18) gives a calibration turned by two segments that no
// check here can tell; the page draws the 20 where the calibration puts it.
func AutoCalibrate(img *image.Gray, twenty Point, rings Rings) (Homography, RefineStats, error) {
	small := halve(img)
	bull, err := findBull(small)
	if err != nil {
		return Homography{}, RefineStats{}, err
	}
	view, err := fitView(small, bull)
	if err != nil {
		return Homography{}, RefineStats{}, err
	}
	// The rotation that puts the 20 (the board's +y) towards the click, to a quarter degree
	want := math.Atan2(twenty.Y/2-bull.Y, twenty.X/2-bull.X)
	turned := func(r float64) Homography {
		return mul(view, Homography{math.Cos(r), -math.Sin(r), 0, math.Sin(r), math.Cos(r), 0, 0, 0, 1})
	}
	rho, bestDiff := 0.0, math.Inf(1)
	for r := 0.0; r < 2*math.Pi; r += math.Pi / 720 {
		q := turned(r).Apply(Point{0, 0.78})
		d := math.Abs(math.Remainder(math.Atan2(q.Y-bull.Y, q.X-bull.X)-want, 2*math.Pi))
		if d < bestDiff {
			rho, bestDiff = r, d
		}
	}
	// Then the beds' own pattern: the click is somewhere on the 20's bed, so within half a segment
	// of where the beds' colours line up best
	rho, dark := alignBeds(small, turned, rho)
	if !dark {
		return Homography{}, RefineStats{}, errors.New("vision: the clicked bed isn't dark, and the 20's is: click the 20")
	}
	h0 := mul(Homography{2, 0, 0, 0, 2, 0, 0, 0, 1}, turned(rho))
	h, stats, err := Refine(img, h0, rings)
	if err != nil {
		return h, stats, err
	}
	if stats.ErrorPx > MaxAutoErrorPx || stats.Points < minAutoPoints {
		return h, stats, fmt.Errorf("vision: the board fits poorly (%d edges, %.2f px off): calibrate by hand", stats.Points, stats.ErrorPx)
	}
	// The click must be on the 20's bed of what was found (a click off the board still gives a rotation)
	if inv, err := h.Inverse(); err != nil {
		return h, stats, err
	} else if p := inv.Apply(twenty); rings.SegmentAt(p).Number != 20 || math.Hypot(p.X, p.Y) <= rings.Bull25 || math.Hypot(p.X, p.Y) > 1 {
		return h, stats, errors.New("vision: the click isn't on the 20's bed of the board found: click the 20")
	}
	return h, stats, nil
}

// MaxAutoErrorPx is the most an automatic calibration's edges may miss it by on average: a good fit
// misses by about 0.25 px on the synthetic board and 0.7–1.1 px on real cameras (their edges are
// softer), while a homography bent to a strongly distorting lens misses by 1.4 px and the board by 7.
const MaxAutoErrorPx = 1.25

// minAutoPoints is the fewest board edges an automatic calibration must rest on. A good one finds
// 690–910 of boardEdges' 1100 (synthetic and real); one at the wrong scale can still fit the edges it
// finds closely (rings on other rings) but finds far fewer: 330–560 on real cameras 10–25 % off.
const minAutoPoints = 600

// alignBeds is the rotation within half a segment of rho at which the beds' alternating colours
// part most (the darker beds' mean apart from the lighter ones'), and whether the 20's bed is the
// darker kind.
func alignBeds(img *image.Gray, turned func(float64) Homography, rho float64) (float64, bool) {
	best, bestSep, dark := rho, -1.0, false
	for r := rho - half; r <= rho+half; r += math.Pi / 1800 {
		h := turned(r)
		var sum [2]float64
		var n [2]float64
		for _, rad := range []float64{0.3, 0.45, 0.78, 0.86} {
			for k := range 200 {
				a := (float64(k) + 0.5) * 2 * math.Pi / 200
				p := Point{rad * math.Cos(a), rad * math.Sin(a)}
				if v, ok := sample(img, h.Apply(p)); ok {
					par := StandardRings.regionAt(p).parity
					sum[par], n[par] = sum[par]+v, n[par]+1
				}
			}
		}
		if n[0] == 0 || n[1] == 0 {
			continue
		}
		if sep := math.Abs(sum[0]/n[0] - sum[1]/n[1]); sep > bestSep {
			best, bestSep, dark = r, sep, sum[0]/n[0] < sum[1]/n[1]
		}
	}
	return best, dark
}

// halve is img at half the size, each pixel the mean of four.
func halve(img *image.Gray) *image.Gray {
	w, h := img.Rect.Dx()/2, img.Rect.Dy()/2
	out := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			i := 2*y*img.Stride + 2*x
			sum := int(img.Pix[i]) + int(img.Pix[i+1]) + int(img.Pix[i+img.Stride]) + int(img.Pix[i+img.Stride+1])
			out.Pix[y*out.Stride+x] = uint8(sum / 4)
		}
	}
	return out
}

// findBull is where the lines along the image's strongest edges meet most.
func findBull(img *image.Gray) (Point, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	at := func(x, y int) float64 { return float64(img.Pix[y*img.Stride+x]) }
	type edge struct{ x, y, dx, dy, m float64 }
	var edges []edge
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			gx := at(x+1, y-1) + 2*at(x+1, y) + at(x+1, y+1) - at(x-1, y-1) - 2*at(x-1, y) - at(x-1, y+1)
			gy := at(x-1, y+1) + 2*at(x, y+1) + at(x+1, y+1) - at(x-1, y-1) - 2*at(x, y-1) - at(x+1, y-1)
			if m := math.Hypot(gx, gy); m > 0 {
				edges = append(edges, edge{float64(x), float64(y), -gy / m, gx / m, m})
			}
		}
	}
	if len(edges) < 100 {
		return Point{}, errors.New("vision: no board in the image")
	}
	slices.SortFunc(edges, func(a, b edge) int { return int(math.Copysign(1, b.m-a.m)) })
	edges = edges[:len(edges)/25] // the strongest 4 %
	votes := make([]float64, w*h)
	reach := 0.6 * float64(min(w, h))
	for _, e := range edges {
		for t := -reach; t <= reach; t++ {
			x, y := int(e.x+t*e.dx), int(e.y+t*e.dy)
			if x >= 0 && x < w && y >= 0 && y < h {
				votes[y*w+x]++
			}
		}
	}
	// The densest 9×9 spot, then its centre of votes
	best, bx, by := -1.0, 0, 0
	for y := 4; y < h-4; y++ {
		for x := 4; x < w-4; x++ {
			var sum float64
			for yy := y - 4; yy <= y+4; yy++ {
				for xx := x - 4; xx <= x+4; xx++ {
					sum += votes[yy*w+xx]
				}
			}
			if sum > best {
				best, bx, by = sum, x, y
			}
		}
	}
	var sx, sy, n float64
	for yy := by - 4; yy <= by+4; yy++ {
		for xx := bx - 4; xx <= bx+4; xx++ {
			v := votes[yy*w+xx]
			sx, sy, n = sx+v*(float64(xx)+0.5), sy+v*(float64(yy)+0.5), n+v
		}
	}
	return Point{sx / n, sy / n}, nil
}

// fitView is the board's view around the bull, without its rotation (the 20 is wherever).
// Along any ray from the bull the brightness changes only at the rings (a bed keeps its colour along
// the ray), so each ray is matched to the treble and double rings' radii, stretched by perspective
// along it; the double ring's outer edge found on every ray gives the board's outer circle as the
// camera sees it (an ellipse), which with the bull fixes the view.
func fitView(img *image.Gray, bull Point) (Homography, error) {
	h := float64(img.Rect.Dy())
	var outer []Point
	for k := range 180 {
		a := float64(k) * 2 * math.Pi / 180
		dx, dy := math.Cos(a), math.Sin(a)
		// The brightness change along the ray, a pixel apart
		maxT := int(0.7 * h)
		change := make([]float64, maxT)
		for t := 2; t < maxT-1; t++ {
			p, okP := sample(img, Point{bull.X + float64(t+1)*dx, bull.Y + float64(t+1)*dy})
			q, okQ := sample(img, Point{bull.X + float64(t-1)*dx, bull.Y + float64(t-1)*dy})
			if okP && okQ {
				change[t] = math.Abs(p - q)
			}
		}
		at := func(t float64) float64 {
			i := int(t)
			if i < 1 || i+1 >= len(change) {
				return 0
			}
			return math.Max(change[i], change[i+1]) // a ring's edge to the pixel
		}
		// t(r) = alpha·r / (1 + beta·r): a line through the bull, seen in perspective
		best, bestOuter := 0.0, 0.0
		for alpha := 0.08 * h; alpha <= 0.8*h; alpha += 0.5 {
			for beta := -0.6; beta <= 0.6001; beta += 0.02 {
				t := func(r float64) float64 { return alpha * r / (1 + beta*r) }
				v := 0.0
				for _, r := range StandardRings.radii()[1:] { // close enough to find the view: Refine fits the rest
					v += at(t(r))
				}
				if v > best {
					best, bestOuter = v, t(1)
				}
			}
		}
		if best > 60 && bestOuter > 0 {
			outer = append(outer, Point{bull.X + bestOuter*dx, bull.Y + bestOuter*dy})
		}
	}
	candidates, err := ellipses(outer, bull)
	if err != nil {
		return Homography{}, err
	}
	// The ellipse that, as a circle round the bull, puts the board's rings where the image changes most
	best, bestScore := Homography{}, -1.0
	for _, q := range candidates {
		view, err := viewFromCircle(q, bull)
		if err != nil {
			continue
		}
		scale, score := scaleOf(img, view)
		if score > bestScore {
			best, bestScore = mul(view, scale), score
		}
	}
	if bestScore < 0 {
		return Homography{}, errors.New("vision: the board's outer ring and the bull don't fit together")
	}
	return best, nil
}

// scaleOf is the scaling that makes view (in which some circle round the bull is the unit circle:
// the double ring, or as often a bright rim round the numbers) one in which the double ring is: the
// brightness change across each circle round the bull, averaged over every direction (so numbers
// and logos fade out), is matched to the board's rings; with how well they matched (the mean
// change at the rings: a view that isn't the board's smears them).
func scaleOf(img *image.Gray, view Homography) (Homography, float64) {
	const step = 0.002
	change := make([]float64, int(1.8/step))
	for i := range change {
		rho := float64(i) * step
		var sum, n float64
		for k := range 360 {
			a := float64(k) * math.Pi / 180
			c, sn := math.Cos(a), math.Sin(a)
			p, okP := sample(img, view.Apply(Point{(rho + 0.006) * c, (rho + 0.006) * sn}))
			q, okQ := sample(img, view.Apply(Point{(rho - 0.006) * c, (rho - 0.006) * sn}))
			if okP && okQ {
				sum, n = sum+math.Abs(p-q), n+1
			}
		}
		if n > 0 {
			change[i] = sum / n
		}
	}
	at := func(rho float64) float64 {
		i := int(math.Round(rho / step))
		if i < 0 || i >= len(change) {
			return 0
		}
		return change[i]
	}
	bestR, best := 1.0, -1.0
	for r := 0.6; r <= 1.7; r += 0.001 { // the unit circle is the board's circle of radius r
		v := 0.0
		for _, w := range StandardRings.radii()[1:] {
			v += at(w / r)
		}
		if v > best {
			bestR, best = r, v
		}
	}
	return Homography{1 / bestR, 0, 0, 0, 1 / bestR, 0, 0, 0, 1}, best
}
