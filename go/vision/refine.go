package vision

import (
	"fmt"
	"image"
	"math"
	"slices"
	"sync"
)

// Refine fits h (a camera's calibration, already within a few pixels) to the board's own edges in
// img, the empty board: each edge point is projected, the nearest brightness change across it
// with the direction its two sides should have (measured from the board's regions through h) is
// taken as where it really is, and h is refitted to those hundreds of points, dropping outliers.
func Refine(img *image.Gray, h Homography, rings Rings) (Homography, RefineStats, error) {
	var stats RefineStats
	for iter := range 6 {
		window := 4.0
		if iter < 3 {
			window = 8 // the first fits may start a few pixels off
		}
		var err error
		if h, stats, _, err = refineOnce(img, h, rings, window); err != nil {
			return h, stats, err
		}
	}
	return h, stats, nil
}

// refineOnce is one round of Refine: the edges found within window pixels of where h puts them,
// and h fitted to them, the farthest left out.
func refineOnce(img *image.Gray, h Homography, rings Rings, window float64) (Homography, RefineStats, []edgeHit, error) {
	found := findEdges(img, h, rings, window)
	if len(found) < 60 {
		return h, RefineStats{}, found, fmt.Errorf("vision: only %d of the board's edges found", len(found))
	}
	fit, err := fitToEdges(found)
	if err != nil {
		return h, RefineStats{}, found, err
	}
	res := make([]float64, len(found))
	for i, e := range found {
		res[i] = e.off(fit)
	}
	cut := 2.5 * math.Max(median(res), 0.3)
	var kept []edgeHit
	for i, e := range found {
		if res[i] <= cut {
			kept = append(kept, e)
		}
	}
	if fit, err = fitToEdges(kept); err != nil {
		return h, RefineStats{}, found, err
	}
	var sum float64
	for _, e := range kept {
		sum += e.off(fit) * e.off(fit)
	}
	return fit, RefineStats{Points: len(kept), ErrorPx: math.Sqrt(sum / float64(len(kept)))}, found, nil
}

// FitRings measures the board's ring wires from every camera's view of the empty board and fits each
// camera to them. It alternates: refit every camera with the rings so far, then take each wire
// circle's radius as the median of where all the cameras found it, rescaled so the outer double wire
// stays 1; until the rings move less than 0.05 mm, then Refine each camera to them. The inner bull's
// wire is too small to find and keeps its size. The cameras must already be calibrated to within a
// few pixels.
func FitRings(imgs []*image.Gray, homs []Homography, rings Rings) (Rings, []Homography, []RefineStats, error) {
	homs, stats := slices.Clone(homs), make([]RefineStats, len(homs))
	for round := range 20 {
		window := 4.0
		if round < 2 {
			window = 8 // the regulation rings may lie a few pixels off this board's
		}
		radii := make([][]float64, len(rings.radii()))
		hits, errs := make([][]edgeHit, len(imgs)), make([]error, len(imgs))
		var wg sync.WaitGroup
		for i, img := range imgs { // the cameras are independent: one core each
			wg.Add(1)
			go func() {
				defer wg.Done()
				homs[i], _, hits[i], errs[i] = refineOnce(img, homs[i], rings, window)
			}()
		}
		wg.Wait()
		for i, found := range hits {
			if errs[i] != nil {
				return rings, homs, stats, fmt.Errorf("vision: camera %d: %w", i, errs[i])
			}
			for _, e := range found { // shift is from where the camera's previous fit put the edge
				if e.edge.ring >= 0 {
					radii[e.edge.ring] = append(radii[e.edge.ring], math.Hypot(e.edge.at.X, e.edge.at.Y)+e.shift)
				}
			}
		}
		for i, rs := range radii[1:] {
			if len(rs) < 10 {
				return rings, homs, stats, fmt.Errorf("vision: only %d points found on ring %d", len(rs), i+1)
			}
		}
		outer := median(radii[5])
		next := Rings{Bull50: rings.Bull50, Bull25: median(radii[1]) / outer, Single: median(radii[2]) / outer, Treble: median(radii[3]) / outer, Outer: median(radii[4]) / outer}
		moved := math.Abs(outer - 1)
		for i, r := range next.radii() {
			moved = math.Max(moved, math.Abs(r-rings.radii()[i]))
		}
		rings = next
		if moved*MMPerUnit < 0.05 {
			for i, img := range imgs {
				wg.Add(1)
				go func() {
					defer wg.Done()
					homs[i], stats[i], errs[i] = Refine(img, homs[i], rings)
				}()
			}
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					return rings, homs, stats, fmt.Errorf("vision: camera %d: %w", i, err)
				}
			}
			return rings, homs, stats, nil
		}
	}
	return rings, homs, stats, fmt.Errorf("vision: the rings didn't settle")
}

// findEdges is where in img each of the board's edges lies, within window pixels across it of where
// h puts it.
func findEdges(img *image.Gray, h Homography, rings Rings, window float64) []edgeHit {
	shade := regionShades(img, h, rings)
	var found []edgeHit
	for _, s := range boardEdges(rings) {
		inner := shade[rings.regionAt(Point{s.at.X - 0.012*s.normal.X, s.at.Y - 0.012*s.normal.Y})]
		outer := shade[rings.regionAt(Point{s.at.X + 0.012*s.normal.X, s.at.Y + 0.012*s.normal.Y})]
		want := outer - inner
		if math.Abs(want) < 15 { // the two sides look alike: no edge to see
			continue
		}
		q, nx, ny, l := imageNormal(h, s)
		if l == 0 {
			continue
		}
		var profile []float64 // the brightness along the normal, every half pixel
		for t := -window - edgeReach; t <= window+edgeReach; t += 0.5 {
			v, ok := sample(img, Point{q.X + t*nx, q.Y + t*ny})
			if !ok {
				v = math.NaN()
			}
			profile = append(profile, v)
		}
		if t, ok := locateEdge(profile, window, 2*wireHalf*l/0.01, want); ok {
			found = append(found, edgeHit{s, Point{q.X + t*nx, q.Y + t*ny}, Point{nx, ny}, t * 0.01 / l})
		}
	}
	return found
}

// imageNormal is where h puts the edge sample s, the direction across its edge in the image
// (perpendicular to the edge's image, not the image of its normal, which perspective slants) towards
// its outer side, and how many pixels 0.01 board units across the edge are there.
func imageNormal(h Homography, s edgeSample) (q Point, nx, ny, l float64) {
	q = h.Apply(s.at)
	along := h.Apply(Point{s.at.X - 0.01*s.normal.Y, s.at.Y + 0.01*s.normal.X})
	out := h.Apply(Point{s.at.X + 0.01*s.normal.X, s.at.Y + 0.01*s.normal.Y})
	tx, ty := along.X-q.X, along.Y-q.Y
	if math.Hypot(tx, ty) == 0 {
		return q, 0, 0, 0
	}
	nx, ny = ty/math.Hypot(tx, ty), -tx/math.Hypot(tx, ty)
	l = (out.X-q.X)*nx + (out.Y-q.Y)*ny
	if l < 0 {
		nx, ny, l = -nx, -ny, -l
	}
	return q, nx, ny, l
}

// edgeHit is a board edge and where in the image its edge was found, with the direction across the
// edge there (only that direction is measured: along the edge it could be anywhere) and how far
// outwards that is from where the homography it was looked for with put it, in board units.
type edgeHit struct {
	edge          edgeSample
	image, normal Point
	shift         float64
}

// off is how far h puts the edge from where it was found, across the edge, in pixels.
func (e edgeHit) off(h Homography) float64 {
	p := h.Apply(e.edge.at)
	return math.Abs((p.X-e.image.X)*e.normal.X + (p.Y-e.image.Y)*e.normal.Y)
}

// fitToEdges is the homography that puts every edge point on the line through where its edge was
// found, across the found direction, by least squares (linear in h: n·(h(p)) = n·q, times h's
// denominator), with both point sets normalised first like FitHomography.
func fitToEdges(es []edgeHit) (Homography, error) {
	src, dst := make([]Point, len(es)), make([]Point, len(es))
	for i, e := range es {
		src[i], dst[i] = e.edge.at, e.image
	}
	ns, ts := normalise(src)
	nd, td := normalise(dst) // a scale and a shift: directions stay as they are
	ls := newLeastSquares(8)
	for i, e := range es {
		x, y, nx, ny := ns[i].X, ns[i].Y, e.normal.X, e.normal.Y
		d := nx*nd[i].X + ny*nd[i].Y
		ls.add(nx*x, nx*y, nx, ny*x, ny*y, ny, -d*x, -d*y, d)
	}
	sol, err := ls.solve()
	if err != nil {
		return Homography{}, err
	}
	tdInv, err := td.Inverse()
	if err != nil {
		return Homography{}, err
	}
	h := mul(tdInv, mul(Homography{sol[0], sol[1], sol[2], sol[3], sol[4], sol[5], sol[6], sol[7], 1}, ts))
	for i := range h {
		h[i] /= h[8]
	}
	return h, nil
}

// wireHalf is half a wire's width in board units (about 1.4 mm across).
const wireHalf = 0.004

// edgeReach is how far past the search window, in pixels, the shades an edge parts are fitted.
const edgeReach = 3.0

// locateEdge is where along profile (samples every half pixel from −window−edgeReach) the board's
// edge lies, within ±window: the centre c of the step from one shade, through a wire wide pixels wide,
// to another, the shades fitted by least squares over the whole profile (every c judged on the same
// samples: judged only near itself, a calm patch beside a soft edge would beat the edge). A wire is brighter or darker than
// both its sides, so the strongest change is at one of its sides, not its centre: fitting the wire
// is what keeps the edge from sitting half a wire off. The step must go the way want says (the
// outer side lighter or darker) by at least 12 levels, which also keeps a narrow ring's other side out (its
// step goes the other way); the fit that explains the profile best wins.
func locateEdge(profile []float64, window, wide, want float64) (float64, bool) {
	at := func(i int) float64 { return -window - edgeReach + 0.5*float64(i) }
	// how much of the 1.5 px the sample at t sees falls inside, on the wire and outside
	cover := func(t, c float64) (in, wire, out float64) {
		lo, hi := t-0.75, t+0.75
		in = math.Max(0, math.Min(hi, c-wide/2)-lo) / 1.5
		out = math.Max(0, hi-math.Max(lo, c+wide/2)) / 1.5
		return in, 1 - in - out, out
	}
	best, bestScore := 0.0, math.Inf(1)
	for c := -window; c <= window; c += 0.25 {
		// Least squares for the inner, wire and outer shades: the normal equations A·sh = b, summed
		// in place (this runs for every edge and every c, so nothing is allocated)
		var a [3][3]float64
		var b [3]float64
		var vv, n float64
		for i, v := range profile {
			if !math.IsNaN(v) {
				in, wire, out := cover(at(i), c)
				row := [3]float64{in, wire, out}
				for r := range 3 {
					for k := range 3 {
						a[r][k] += row[r] * row[k]
					}
					b[r] += row[r] * v
				}
				vv += v * v
				n++
			}
		}
		if n < 6 {
			continue
		}
		reg := a
		for r := range 3 {
			reg[r][r] += 1e-3 // a wire too thin to see still solves
		}
		sh, ok := solve3(reg, b)
		if !ok || (sh[2]-sh[0])*math.Copysign(1, want) < 12 {
			continue
		}
		// The squared residual, Σ(v − row·sh)², from the same sums
		ssd := vv
		for r := range 3 {
			ssd -= 2 * sh[r] * b[r]
			for k := range 3 {
				ssd += sh[r] * a[r][k] * sh[k]
			}
		}
		if ssd/n < bestScore {
			best, bestScore = c, ssd/n
		}
	}
	return best, !math.IsInf(bestScore, 1)
}

// solve3 is x with m·x = v, by Cramer's rule; false when m is singular.
func solve3(m [3][3]float64, v [3]float64) ([3]float64, bool) {
	det3 := func(m [3][3]float64) float64 {
		return m[0][0]*(m[1][1]*m[2][2]-m[1][2]*m[2][1]) - m[0][1]*(m[1][0]*m[2][2]-m[1][2]*m[2][0]) + m[0][2]*(m[1][0]*m[2][1]-m[1][1]*m[2][0])
	}
	d := det3(m)
	if math.Abs(d) < 1e-12 {
		return [3]float64{}, false
	}
	var x [3]float64
	for c := range 3 {
		mc := m
		for r := range 3 {
			mc[r][c] = v[r]
		}
		x[c] = det3(mc) / d
	}
	return x, true
}

// RefineStats is how a fitted calibration fits the edges it found.
type RefineStats struct {
	Points  int     `json:"points"`
	ErrorPx float64 `json:"errorPx"` // root mean square distance of the edges found from the fit
}

// region is a part of the board with one colour: a single bed, a treble or double ring segment
// (both by the parity of their number, as colours alternate), the bulls, or outside.
type region struct {
	kind   string // bull, outerbull, single, ring, outside
	parity int
}

func (rs Rings) regionAt(p Point) region {
	r := math.Hypot(p.X, p.Y)
	switch {
	case r <= rs.Bull50:
		return region{"bull", 0}
	case r <= rs.Bull25:
		return region{"outerbull", 0}
	case r > 1:
		return region{"outside", 0}
	}
	cw := math.Mod(math.Pi/2-math.Atan2(p.Y, p.X)+2*math.Pi+half, 2*math.Pi)
	parity := int(cw/(2*half)) % 2
	if rs.ring(r) {
		return region{"ring", parity}
	}
	return region{"single", parity}
}

// regionShades is each region's mean gray in img, through h, sampled away from its edges.
func regionShades(img *image.Gray, h Homography, rings Rings) map[region]float64 {
	sums, counts := map[region]float64{}, map[region]float64{}
	for _, r := range []float64{rings.Bull50 / 2, (rings.Bull50 + rings.Bull25) / 2, 0.3, 0.45, (rings.Single + rings.Treble) / 2, 0.78, (rings.Outer + 1) / 2, 1.1} {
		for k := range 80 {
			a := (float64(k) + 0.25) * 2 * math.Pi / 80 // off the radial wires
			p := Point{r * math.Cos(a), r * math.Sin(a)}
			if v, ok := sample(img, h.Apply(p)); ok {
				reg := rings.regionAt(p)
				sums[reg] += v
				counts[reg]++
			}
		}
	}
	out := map[region]float64{}
	for reg, n := range counts {
		out[reg] = sums[reg] / n
	}
	return out
}

// edgeSample is a point on one of the board's edges and the direction across it; ring is the
// wire circle it is on (an index into Rings.radii), -1 on a radial wire.
type edgeSample struct {
	at, normal Point
	ring       int
}

// boardEdges is points on the board's edges with the direction across each: the bull's, the
// treble and double rings' circles, and the radial wires between the beds (away from the rings and
// the bull, where four colours meet).
func boardEdges(rings Rings) []edgeSample {
	var out []edgeSample
	for i, r := range rings.radii() {
		n := 120
		switch i {
		case 0:
			continue // the inner bull's wire is too small to see
		case 1:
			n = 24
		}
		for k := range n {
			a := (float64(k) + 0.5) * 2 * math.Pi / float64(n)
			c, s := math.Cos(a), math.Sin(a)
			out = append(out, edgeSample{Point{r * c, r * s}, Point{c, s}, i})
		}
	}
	for k := range 20 {
		a := math.Pi/2 - float64(k)*2*half - half // the wire between two segments
		c, s := math.Cos(a), math.Sin(a)
		for r := 0.16; r <= 0.55; r += 0.03 {
			out = append(out, edgeSample{Point{r * c, r * s}, Point{-s, c}, -1})
		}
		for r := 0.66; r <= 0.93; r += 0.03 {
			out = append(out, edgeSample{Point{r * c, r * s}, Point{-s, c}, -1})
		}
	}
	return out
}
