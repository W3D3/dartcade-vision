package vision

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
)

// conic is ax² + bxy + cy² + dx + ey + f = 0.
type conic [6]float64

func (q conic) at(p Point) float64 {
	return q[0]*p.X*p.X + q[1]*p.X*p.Y + q[2]*p.Y*p.Y + q[3]*p.X + q[4]*p.Y + q[5]
}

// distance is roughly how far p is from the conic, in pixels: its value over its gradient's size.
func (q conic) distance(p Point) float64 {
	gx, gy := 2*q[0]*p.X+q[1]*p.Y+q[3], q[1]*p.X+2*q[2]*p.Y+q[4]
	return math.Abs(q.at(p)) / math.Max(math.Hypot(gx, gy), 1e-9)
}

// fitEllipse is the least squares conic through ps with a + c = 1 (in coordinates around origin,
// for conditioning; the result is in the original ones).
func fitConic(ps []Point, origin Point) (conic, error) {
	ls := newLeastSquares(5)
	for _, p := range ps {
		x, y := p.X-origin.X, p.Y-origin.Y
		ls.add(x*x-y*y, x*y, x, y, 1, -y*y)
	}
	v, err := ls.solve()
	if err != nil {
		return conic{}, err
	}
	a, b, c, d, e, f := v[0], v[1], 1-v[0], v[2], v[3], v[4]
	// Back to the original coordinates: x → x − ox, y → y − oy
	ox, oy := origin.X, origin.Y
	return conic{
		a, b, c,
		d - 2*a*ox - b*oy,
		e - 2*c*oy - b*ox,
		f + a*ox*ox + b*ox*oy + c*oy*oy - d*ox - e*oy,
	}, nil
}

// ellipses are the ellipses round centre that many of ps lie on (within 2 px), best supported
// first, each refitted to its points: several, as a bright rim round the numbers can draw as many
// rays as the double ring, and an ellipse half on each can be the best supported.
func ellipses(ps []Point, centre Point) ([]conic, error) {
	if len(ps) < 20 {
		return nil, fmt.Errorf("vision: the board's outer ring found on only %d rays", len(ps))
	}
	type found struct{ in []int }
	var all []found
	rng := rand.New(rand.NewPCG(1, 2)) // fixed, so a frame always calibrates the same way
	for range 2000 {
		var pick []Point
		for range 5 {
			pick = append(pick, ps[rng.IntN(len(ps))])
		}
		q, err := fitConic(pick, centre)
		if err != nil || q.at(centre)*q[0] >= 0 { // not an ellipse around the bull
			continue
		}
		var in []int
		for k, p := range ps {
			if q.distance(p) < 2 {
				in = append(in, k)
			}
		}
		if len(in) >= len(ps)/4 {
			all = append(all, found{in})
		}
	}
	slices.SortStableFunc(all, func(a, b found) int { return len(b.in) - len(a.in) })
	var out []conic
	var kept [][]int
	for _, f := range all {
		if len(kept) == 6 {
			break
		}
		if slices.ContainsFunc(kept, func(k []int) bool { return shared(k, f.in) > len(f.in)*4/5 }) {
			continue // much the same points as a better one
		}
		var pts []Point
		for _, k := range f.in {
			pts = append(pts, ps[k])
		}
		q, err := fitConic(pts, centre)
		if err != nil {
			continue
		}
		kept, out = append(kept, f.in), append(out, q)
	}
	if len(out) == 0 {
		return nil, errors.New("vision: the board's outer ring is no ellipse")
	}
	return out, nil
}

// shared is how many of the sorted indices a and b have in common.
func shared(a, b []int) int {
	n := 0
	for _, k := range b {
		if _, ok := slices.BinarySearch(a, k); ok {
			n++
		}
	}
	return n
}

// viewFromCircle is the board's view (board units → pixels, up to a rotation) in which the unit
// circle is q and the board's centre is c. With H's columns h1, h2, c: H maps the unit circle onto q
// when h1 and h2 lie on c's polar line (the image of the line at infinity) and are conjugate with
// equal norms under q, which fixes them up to a rotation.
func viewFromCircle(q conic, c Point) (Homography, error) {
	m := [3][3]float64{{q[0], q[1] / 2, q[3] / 2}, {q[1] / 2, q[2], q[4] / 2}, {q[3] / 2, q[4] / 2, q[5]}}
	cv := [3]float64{c.X, c.Y, 1}
	form := func(a, b [3]float64) float64 {
		var s float64
		for i := range 3 {
			for j := range 3 {
				s += a[i] * m[i][j] * b[j]
			}
		}
		return s
	}
	var l [3]float64 // the polar of c
	for i := range 3 {
		for j := range 3 {
			l[i] += m[i][j] * cv[j]
		}
	}
	u := cross(l, [3]float64{0, 0, 1})
	v := cross(l, u)
	kappa := -form(cv, cv)
	// q restricted to the polar line, over kappa: must be positive definite
	a, b, d := form(u, u)/kappa, form(u, v)/kappa, form(v, v)/kappa
	if a <= 0 || a*d-b*b <= 0 {
		return Homography{}, errors.New("vision: the board's outer ring and the bull don't fit together")
	}
	// The inverse square root of [a b; b d]
	tr, det := a+d, a*d-b*b
	sq := math.Sqrt(det)
	t := math.Sqrt(tr + 2*sq)
	ra, rb, rd := (a+sq)/t, b/t, (d+sq)/t // the square root
	idet := ra*rd - rb*rb
	ia, ib, id := rd/idet, -rb/idet, ra/idet
	var h1, h2 [3]float64
	for i := range 3 {
		h1[i] = u[i]*ia + v[i]*ib
		h2[i] = u[i]*ib + v[i]*id
	}
	h := Homography{h1[0], h2[0], cv[0], h1[1], h2[1], cv[1], h1[2], h2[2], cv[2]}
	// Not mirrored: the board's +x then +y turn the other way round in the image (its y is down)
	p1, p2 := h.Apply(Point{1, 0}), h.Apply(Point{0, 1})
	if (p1.X-c.X)*(p2.Y-c.Y)-(p1.Y-c.Y)*(p2.X-c.X) > 0 {
		h = Homography{h1[0], -h2[0], cv[0], h1[1], -h2[1], cv[1], h1[2], -h2[2], cv[2]}
	}
	for i := range h {
		h[i] /= h[8]
	}
	return h, nil
}

func cross(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
