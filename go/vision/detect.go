package vision

import (
	"image"
	"math"
	"slices"
)

// Detector finds a new dart's tip by comparing each camera's frame before and after it landed.
// Classical, no learned model: the pixels that changed, their largest connected blob, the two ends
// of its main axis, and the end the cameras agree on is the tip (see Locate).
type Detector struct {
	toBoard   []Homography // image → board, per camera
	toImage   []Homography // board → image, per camera
	region    [][]bool     // per camera, the pixels on or near the board; built from the first frame
	Threshold uint8        // a pixel changed when it differs by more than this
	MinArea   int          // smaller blobs are noise
	Rings     Rings        // the board's, for how sure a dart is
	// Locator, when set, locates darts in Locate's place (the Rust detector, see UseExternal).
	Locator func(before, after, empty []*image.Gray) (Point, []Sighting, bool)
}

// regionR is how far round the board pixels count, in board units: past the number ring, so a
// dart's flight standing out of the board near the double is still part of its blob, but not a
// person walking past the side of the frame.
const regionR = 1.4

// Sighting is one camera's estimate of the tip.
type Sighting struct {
	Cam   int
	Tip   Point // board units
	Pixel Point // the tip in the camera's image
	Area  int   // pixels in the blob
}

// NewDetector takes each camera's calibration (board → image) and the board's rings.
func NewDetector(cams []Homography, rings Rings) (*Detector, error) {
	d := &Detector{Threshold: 25, MinArea: 40, Rings: rings}
	for _, h := range cams {
		inv, err := h.Inverse()
		if err != nil {
			return nil, err
		}
		d.toBoard, d.toImage = append(d.toBoard, inv), append(d.toImage, h)
	}
	return d, nil
}

// Changed is the share of the board's pixels that differ between a and b, over every camera.
func (d *Detector) Changed(a, b []*image.Gray) float64 {
	var n, total int
	for i := range a {
		region := d.regionOf(i, a[i])
		for j, v := range a[i].Pix {
			if region[j] {
				total++
				if absDiff(v, b[i].Pix[j]) > d.Threshold {
					n++
				}
			}
		}
	}
	if total == 0 {
		return 0
	}
	return float64(n) / float64(total)
}

func (d *Detector) regionOf(cam int, img *image.Gray) []bool {
	if d.region == nil {
		d.region = make([][]bool, len(d.toBoard))
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if len(d.region[cam]) != w*h {
		r := make([]bool, w*h)
		for i := range r {
			p := d.toBoard[cam].Apply(Point{float64(i%w) + 0.5, float64(i/w) + 0.5})
			r[i] = math.Hypot(p.X, p.Y) <= regionR
		}
		d.region[cam] = r
	}
	return d.region[cam]
}

// Locate is where the dart that appeared between before and after landed. Each camera sees the
// dart as a blob with two ends. Only the tip lies on the board plane, so only the tip maps to the
// same board point from every camera; the flight, standing out of the plane, maps somewhere
// different from each. So the tip is the end the cameras agree on, and the answer the median of
// their chosen ends: a camera that saw something else (a shadow, a hand) is outvoted rather than
// dropped, which on the owner's board stills scored more darts right than any cut-off. Two or more
// cameras must see a dart (one camera alone can't score it), unless the rig has just one, which
// falls back to the blob's narrower end. empty is the board before the visit's first dart (nil: not
// known): it separates the new dart from a dart it knocked when the two merged into one blob.
func (d *Detector) Locate(before, after, empty []*image.Gray) (Point, []Sighting, bool) {
	if d.Locator != nil {
		return d.Locator(before, after, empty)
	}
	// A camera's candidates for the tip: both ends of its largest change, and of its next largest
	// if they're shaped like a dart (an old dart knocked, a shadow, a flight can be the largest)
	type cand struct {
		px, board Point
		area      int
	}
	type view struct {
		cam   int
		cands []cand // the largest change's narrower end first
	}
	var views []view
	for cam := range before {
		v := view{cam: cam}
		region := d.regionOf(cam, before[cam])
		found := blobs(before[cam], after[cam], region, d.Threshold, 3)
		if empty != nil && len(found) > 0 && elongation(found[0]) < mergedElongation {
			// Not one dart's shape: the new dart and one it knocked merged. Only what was still empty
			// board before can be the new dart.
			region = slices.Clone(region)
			for i, v := range before[cam].Pix {
				region[i] = region[i] && absDiff(v, empty[cam].Pix[i]) <= d.Threshold
			}
			found = blobs(before[cam], after[cam], region, d.Threshold, 3)
		}
		for i, blob := range found {
			if len(blob) < max(d.MinArea, minDartBlob(after[cam])) { // a speck is no camera's view of a dart
				break
			}
			if i > 0 && elongation(blob) < 3 {
				continue
			}
			ends := endsOf(blob)
			for j, p := range ends {
				p = followTip(before[cam], after[cam], p, ends[1-j], d.Threshold/2)
				v.cands = append(v.cands, cand{p, d.toBoard[cam].Apply(p), len(blob)})
			}
		}
		if len(v.cands) > 0 {
			views = append(views, v)
		}
	}
	sighting := func(v view, c cand) Sighting {
		return Sighting{Cam: v.cam, Tip: c.board, Pixel: c.px, Area: c.area}
	}
	if len(views) < min(2, len(d.toBoard)) {
		var seen []Sighting
		for _, v := range views {
			seen = append(seen, sighting(v, v.cands[0]))
		}
		return Point{}, seen, false
	}
	nearest := func(v view, p Point) cand {
		best := v.cands[0]
		for _, c := range v.cands[1:] {
			if dist(c.board, p) < dist(best.board, p) {
				best = c
			}
		}
		return best
	}
	// The candidate the other cameras come closest to agreeing with
	best, bestCost := views[0].cands[0].board, math.Inf(1)
	for _, v := range views {
		for _, c := range v.cands {
			var cost float64
			for _, o := range views {
				if o.cam != v.cam {
					cost += dist(c.board, nearest(o, c.board).board)
				}
			}
			if cost < bestCost {
				best, bestCost = c.board, cost
			}
		}
	}
	var seen []Sighting
	for _, v := range views {
		seen = append(seen, sighting(v, nearest(v, best)))
	}
	seen = withoutSlivers(seen)
	xs, ys := make([]float64, len(seen)), make([]float64, len(seen))
	for i, s := range seen {
		xs[i], ys[i] = s.Tip.X, s.Tip.Y
	}
	tip := Point{median(xs), median(ys)}
	if math.Hypot(tip.X, tip.Y) > 1.3 { // off the board: not a dart
		return Point{}, seen, false
	}
	if spread, _ := d.Rings.Assess(tip, seen); spread > refineMM {
		tip = d.overlapTip(before, after, tip)
	}
	return tip, seen, true
}

// mergedElongation: a camera's largest change less elongated than this is two darts merged (one
// dart alone was 4–15 on the owner's board, a new dart merged with one it knocked about 2).
const mergedElongation = 3

// refineMM: cameras' tips further apart than this are settled by overlapTip. On the owner's labelled
// darts that took segments right from 42 % to 50 % and the p90 error from 16 to 10 mm (two darts got
// worse, three much better).
const refineMM = 10

// overlapMM is how far from the cameras' answer overlapTip looks: further out, the overlap of
// barrels and flights (thicker than the tip) wins.
const overlapMM = 25

// overlapTip is the point near p where every camera's change overlaps most. Only the tip lies on
// the board, so only there do the cameras' changes meet (the board view shows it white): a camera
// whose change thins out toward the tip stops short of it on its own, and the median with it.
func (d *Detector) overlapTip(before, after []*image.Gray, near Point) Point {
	const cell, box = 3.0 / 540, 2 // about 1 mm; the overlap is summed over 5×5 cells, so one noisy cell doesn't win
	n := int(math.Ceil(overlapMM/MMPerUnit/cell)) + box
	side := 2*n + 1
	at := func(i, j int) Point { return Point{near.X + float64(i-n)*cell, near.Y + float64(j-n)*cell} }
	score := make([]float64, side*side)
	for j := range side {
		for i := range side {
			m, seen := 1.0, 0
			for c, h := range d.toImage {
				q := h.Apply(at(i, j))
				a, okA := sample(after[c], q)
				b, okB := sample(before[c], q)
				if !okA || !okB {
					continue
				}
				seen++
				m = math.Min(m, math.Max(0, math.Min(1, (math.Abs(a-b)-8)/25)))
			}
			if seen >= 2 {
				score[j*side+i] = m
			}
		}
	}
	best, bestV := near, 0.0
	for j := box; j < side-box; j++ {
		for i := box; i < side-box; i++ {
			if dist(at(i, j), near)*MMPerUnit > overlapMM {
				continue
			}
			v := 0.0
			for dy := -box; dy <= box; dy++ {
				for dx := -box; dx <= box; dx++ {
					v += score[(j+dy)*side+i+dx]
				}
			}
			if v > bestV {
				best, bestV = at(i, j), v
			}
		}
	}
	return best
}

// dartBlob is the smallest dart's blob as a share of a camera's frame: 120 px at 1280×720 (on
// the owner's board the faintest dart was 210 px, light glinting on flights at most 53).
const dartBlob = 120.0 / (1280 * 720)

// withoutSlivers leaves out the cameras that see only a sliver of the dart (the rest behind darts
// already in the board): their tip is far off while another camera sees many times more of it.
func withoutSlivers(seen []Sighting) []Sighting {
	big := 0
	for _, s := range seen {
		big = max(big, s.Area)
	}
	return slices.DeleteFunc(seen, func(s Sighting) bool { return s.Area*sliverShare < big })
}

// sliverShare: a camera whose dart is under 1/sliverShare of the best camera's is left out. On the
// owner's labelled darts, sightings that small were up to 110 mm off.
const sliverShare = 15

func minDartBlob(img *image.Gray) int { return int(dartBlob * float64(len(img.Pix))) }

// Onsets is when each camera first sees a dart-sized change in the clip, after its first shot.
func (d *Detector) Onsets(clip []Shot) []int64 {
	if len(clip) < 2 {
		return nil
	}
	out := make([]int64, len(clip[0].View))
	for cam := range out {
		out[cam] = -1
		for _, sh := range clip[1:] {
			first, now := clip[0].View[cam], sh.View[cam]
			if len(largestBlob(first, now, d.regionOf(cam, now), d.Threshold)) >= minDartBlob(now) {
				out[cam] = sh.At.Sub(clip[0].At).Milliseconds()
				break
			}
		}
	}
	return out
}

// Empty reports whether no camera sees anything dart-sized that differs from the empty board.
func (d *Detector) Empty(empty, now []*image.Gray) bool {
	for cam := range now {
		if len(largestBlob(empty[cam], now[cam], d.regionOf(cam, now[cam]), d.Threshold)) >= minDartBlob(now[cam]) {
			return false
		}
	}
	return true
}

// Unseen is how many cameras don't see a dart's worth of changed pixels between before and after.
// It runs on every shot while a late camera is waited for, so it only counts (no blob search: on
// the owner's Pi that made the tracker fall behind its 30 shots a second).
func (d *Detector) Unseen(before, after []*image.Gray) int {
	n := 0
	for cam := range after {
		region, changed := d.regionOf(cam, after[cam]), 0
		for i, v := range after[cam].Pix {
			if region[i] && absDiff(v, before[cam].Pix[i]) > d.Threshold {
				changed++
			}
		}
		if changed < minDartBlob(after[cam]) {
			n++
		}
	}
	return n
}

// Removed reports whether the change from before to after took something away: in most of the
// cameras that see a change, most of its pixels now look as they do on the empty board. A dart
// pulled out looks like that; a dart landing doesn't (it covers the board where it lands).
func (d *Detector) Removed(before, after, empty []*image.Gray) bool {
	seen, back := 0, 0
	for cam := range after {
		blob := largestBlob(before[cam], after[cam], d.regionOf(cam, after[cam]), d.Threshold)
		if len(blob) < minDartBlob(after[cam]) {
			continue
		}
		seen++
		same := 0
		for _, p := range blob {
			i := p.Y*after[cam].Stride + p.X
			if absDiff(after[cam].Pix[i], empty[cam].Pix[i]) <= d.Threshold {
				same++
			}
		}
		if same*10 > len(blob)*6 {
			back++
		}
	}
	return seen > 0 && back*2 > seen
}

// Confidence levels of a scored dart.
const (
	Sure   = "sure"   // two or more cameras, all in its segment, within 6 mm, and clear of the bed's edges
	Likely = "likely" // in between
	Unsure = "unsure" // fewer than two cameras put it in its segment, or they were over 20 mm apart
)

// Assess is how far the cameras' tips lie from the answer at most (mm) and how sure the answer's
// segment is: a rule of thumb from the cameras' agreement and how close the tip is to a wire, not
// a probability. Sure needs the tip at least max(3 mm, spread) from the nearest ring or radial
// wire: on the owner's labelled darts that rule left every wrong dart out of "sure" (14 of 14),
// most of the near misses being single against treble a few millimetres from the ring.
func (rs Rings) Assess(tip Point, seen []Sighting) (spreadMM float64, level string) {
	seg, agree := rs.SegmentAt(tip).Name, 0
	for _, s := range seen {
		spreadMM = math.Max(spreadMM, dist(s.Tip, tip)*MMPerUnit)
		if rs.SegmentAt(s.Tip).Name == seg {
			agree++
		}
	}
	switch {
	case agree < 2 || spreadMM > 20:
		return spreadMM, Unsure
	case agree == len(seen) && len(seen) >= 2 && spreadMM <= 6 && rs.edgeMM(tip) >= math.Max(3, spreadMM):
		return spreadMM, Sure
	default:
		return spreadMM, Likely
	}
}

// edgeMM is how far p is from the nearest wire: a ring, or (outside the bull) a radial wire.
func (rs Rings) edgeMM(p Point) float64 {
	r := math.Hypot(p.X, p.Y)
	d := math.Inf(1)
	for _, w := range rs.radii() {
		d = math.Min(d, math.Abs(r-w))
	}
	if r > rs.Bull25 {
		cw := math.Mod(math.Pi/2-math.Atan2(p.Y, p.X)+2*math.Pi, 2*math.Pi)
		u := math.Mod(cw+half, 2*half) // the wires sit half a segment either side of its centre
		d = math.Min(d, r*math.Sin(math.Min(u, 2*half-u)))
	}
	return d * MMPerUnit
}

func dist(a, b Point) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }

// largestBlob is the changed pixels (as x, y) inside region of the largest region that changed. Changed pixels
// up to joinPx apart count as one region: where a part of the dart has the gray of the bed behind
// it, it leaves a gap that would otherwise split the dart in two.
func largestBlob(a, b *image.Gray, region []bool, threshold uint8) []image.Point {
	if bs := blobs(a, b, region, threshold, 1); len(bs) > 0 {
		return bs[0]
	}
	return nil
}

// blobs is the n largest regions that changed, largest first (see largestBlob).
func blobs(a, b *image.Gray, region []bool, threshold uint8, n int) [][]image.Point {
	const joinPx = 2
	w, h := a.Rect.Dx(), a.Rect.Dy()
	changed := make([]bool, w*h)
	for i, v := range a.Pix {
		changed[i] = region[i] && absDiff(v, b.Pix[i]) > threshold
	}
	label := make([]int32, w*h) // 0: outside every region or not visited; -1: inside, not yet visited
	for i, c := range changed {
		if !c {
			continue
		}
		x, y := i%w, i/w
		for yy := max(0, y-joinPx); yy <= min(h-1, y+joinPx); yy++ {
			for xx := max(0, x-joinPx); xx <= min(w-1, x+joinPx); xx++ {
				label[yy*w+xx] = -1
			}
		}
	}
	var all [][]image.Point
	var cur []image.Point
	var stack []int
	next := int32(0)
	for start, l := range label {
		if l != -1 {
			continue
		}
		next++
		cur = cur[:0]
		stack = append(stack[:0], start)
		label[start] = next
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := i%w, i/w
			if changed[i] {
				cur = append(cur, image.Pt(x, y))
			}
			for _, n := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
				if n[0] >= 0 && n[0] < w && n[1] >= 0 && n[1] < h && label[n[1]*w+n[0]] == -1 {
					label[n[1]*w+n[0]] = next
					stack = append(stack, n[1]*w+n[0])
				}
			}
		}
		if len(cur) >= 20 { // smaller is noise, never a dart
			all = append(all, slices.Clone(cur))
		}
	}
	slices.SortFunc(all, func(x, y []image.Point) int { return len(y) - len(x) })
	return all[:min(n, len(all))]
}

// endsOf is the two ends of the blob's main axis in pixel coordinates, the narrower end first.
func endsOf(blob []image.Point) [2]Point {
	var mx, my float64
	for _, p := range blob {
		mx, my = mx+float64(p.X), my+float64(p.Y)
	}
	n := float64(len(blob))
	mx, my = mx/n, my/n
	var sxx, syy, sxy float64
	for _, p := range blob {
		dx, dy := float64(p.X)-mx, float64(p.Y)-my
		sxx, syy, sxy = sxx+dx*dx, syy+dy*dy, sxy+dx*dy
	}
	a := 0.5 * math.Atan2(2*sxy, sxx-syy)
	ux, uy := math.Cos(a), math.Sin(a)
	along, across := make([]float64, len(blob)), make([]float64, len(blob))
	lo, hi := math.Inf(1), math.Inf(-1)
	for i, p := range blob {
		dx, dy := float64(p.X)-mx, float64(p.Y)-my
		along[i], across[i] = dx*ux+dy*uy, -dx*uy+dy*ux
		lo, hi = math.Min(lo, along[i]), math.Max(hi, along[i])
	}
	// The width of each end's last fifth: the narrower end is likelier the tip
	end := 0.2 * (hi - lo)
	var loEnd, hiEnd []float64
	for i, t := range along {
		if t <= lo+end {
			loEnd = append(loEnd, across[i])
		}
		if t >= hi-end {
			hiEnd = append(hiEnd, across[i])
		}
	}
	// Each end is the pixels within a pixel of it, at their centres
	at := func(t float64) Point {
		var tx, ty, k float64
		for i, p := range blob {
			if math.Abs(along[i]-t) <= 1 {
				tx, ty, k = tx+float64(p.X)+0.5, ty+float64(p.Y)+0.5, k+1
			}
		}
		return Point{tx / k, ty / k}
	}
	if stddev(hiEnd) < stddev(loEnd) {
		return [2]Point{at(hi), at(lo)}
	}
	return [2]Point{at(lo), at(hi)}
}

// followTip walks on from end, away from other (the blob's other end), while the line still
// differs from before by more than threshold (within a pixel across), up to 40 px: the steel point
// is thin and close to the board's own colour, so the blob, cut at the detector's threshold, often
// stops short of it (on the owner's board in 9 of 46 camera views).
func followTip(before, after *image.Gray, end, other Point, threshold uint8) Point {
	dx, dy := end.X-other.X, end.Y-other.Y
	l := math.Hypot(dx, dy)
	if l == 0 {
		return end
	}
	dx, dy = dx/l, dy/l
	last, gap := end, 0
	for t := 1.0; t <= 40; t++ {
		p := Point{end.X + t*dx, end.Y + t*dy}
		found := false
		for _, w := range []float64{-1, 0, 1} {
			q := Point{p.X - w*dy, p.Y + w*dx}
			a, okA := sample(after, q)
			b, okB := sample(before, q)
			if okA && okB && math.Abs(a-b) > float64(threshold) {
				found = true
				break
			}
		}
		if found {
			last, gap = p, 0
		} else if gap++; gap > 2 {
			break
		}
	}
	return last
}

// elongation is how much longer than wide the blob is (the square root of its covariance's
// eigenvalues' ratio): a dart is long and thin, a shadow or a hand is not.
func elongation(blob []image.Point) float64 {
	var mx, my float64
	for _, p := range blob {
		mx, my = mx+float64(p.X), my+float64(p.Y)
	}
	n := float64(len(blob))
	mx, my = mx/n, my/n
	var sxx, syy, sxy float64
	for _, p := range blob {
		dx, dy := float64(p.X)-mx, float64(p.Y)-my
		sxx, syy, sxy = sxx+dx*dx, syy+dy*dy, sxy+dx*dy
	}
	tr, det := sxx+syy, sxx*syy-sxy*sxy
	disc := math.Sqrt(math.Max(0, tr*tr/4-det))
	l1, l2 := tr/2+disc, tr/2-disc
	return math.Sqrt(l1 / math.Max(l2, 1e-9))
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func median(v []float64) float64 {
	s := slices.Sorted(slices.Values(v))
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

func stddev(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	var m, s float64
	for _, x := range v {
		m += x
	}
	m /= float64(len(v))
	for _, x := range v {
		s += (x - m) * (x - m)
	}
	return math.Sqrt(s / float64(len(v)))
}
