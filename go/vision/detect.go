package vision

import (
	"errors"
	"image"
	"log/slog"
	"math"
	"slices"

	"github.com/W3D3/dartcade-vision/go/detect"
)

// Detector compares each camera's frames: how much changed, and whether a dart's worth did. Where a
// new dart landed, the dartcade-vision binary finds (see Locate).
type Detector struct {
	toBoard   []Homography // image → board, per camera
	toImage   []Homography // board → image, per camera
	region    [][]bool     // per camera, the pixels on or near the board; built from the first frame
	Threshold uint8        // a pixel changed when it differs by more than this
	Rings     Rings        // the board's
	bin       string
	ext       *detect.Detector
	// Locator, when set, locates darts in Locate's place.
	Locator func(before, after, empty []*image.Gray) (Point, []Sighting, Outcome)
	// Fail, when set, is told why the binary couldn't locate a dart.
	Fail func(error)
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

// NewDetector takes each camera's calibration (board → image), the board's rings and the path of
// the dartcade-vision binary.
func NewDetector(cams []Homography, rings Rings, bin string) (*Detector, error) {
	d := &Detector{Threshold: 25, Rings: rings, bin: bin}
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

// Outcome is what Locate found between two boards: a dart that landed, a bounce-out (the board
// changed but no camera saw a dart land), or nothing.
type Outcome string

const (
	Landed  Outcome = "dart"
	Bounced Outcome = "bounce"
	Nothing Outcome = "none"
)

// Locate is where the dart that appeared between before and after landed, and each camera's view
// of it, as the dartcade-vision binary finds them. empty is the board before the visit's first
// dart (nil: not known). The binary starts on the first dart: its frames give the cameras' sizes.
func (d *Detector) Locate(before, after, empty []*image.Gray) (Point, []Sighting, Outcome) {
	if d.Locator != nil {
		return d.Locator(before, after, empty)
	}
	if d.ext == nil {
		cams := make([]detect.Camera, len(d.toImage))
		for i, h := range d.toImage {
			b := after[i].Bounds()
			cams[i] = detect.Camera{Homography: [9]float64(h), Width: b.Dx(), Height: b.Dy()}
		}
		var err error
		if d.ext, err = detect.Start(d.bin, cams, detect.Rings(d.Rings)); err != nil {
			d.ext = nil
			d.fail(err)
			return Point{}, nil, Nothing
		}
	}
	r, err := d.ext.Locate(empty, before, after)
	if err != nil {
		if !errors.Is(err, detect.ErrRefused) { // dead or out of step: the next dart starts it again
			d.Close()
		}
		d.fail(err)
		return Point{}, nil, Nothing
	}
	var seen []Sighting
	for i, c := range r.Cameras {
		if c.Saw != "dart" || c.Tip == nil {
			continue
		}
		s := Sighting{Cam: i, Tip: Point{c.Tip.X, c.Tip.Y}, Area: c.AddedPx}
		if c.TipPixel != nil {
			s.Pixel = Point{c.TipPixel.X, c.TipPixel.Y}
		}
		seen = append(seen, s)
	}
	slog.Info("dartcade-vision", "result", r.Result, "segment", r.Segment.Name, "agreement", r.Agreement)
	return Point{r.Tip.X, r.Tip.Y}, seen, Outcome(r.Result)
}

func (d *Detector) fail(err error) {
	slog.Error("dartcade-vision", "err", err)
	if d.Fail != nil {
		d.Fail(err)
	}
}

// Close stops the binary, if it was started.
func (d *Detector) Close() {
	if d.ext != nil {
		d.ext.Close()
		d.ext = nil
	}
}

// dartBlob is the smallest dart's blob as a share of a camera's frame: 120 px at 1280×720 (on
// the owner's board the faintest dart was 210 px, light glinting on flights at most 53).
const dartBlob = 120.0 / (1280 * 720)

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
	return len(after) - len(d.Seeing(before, after))
}

// Seeing is the cameras that see a dart's worth of changed pixels between before and after.
func (d *Detector) Seeing(before, after []*image.Gray) []int {
	var cams []int
	for cam := range after {
		region, changed := d.regionOf(cam, after[cam]), 0
		for i, v := range after[cam].Pix {
			if region[i] && absDiff(v, before[cam].Pix[i]) > d.Threshold {
				changed++
			}
		}
		if changed >= minDartBlob(after[cam]) {
			cams = append(cams, cam)
		}
	}
	return cams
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

// Parts tells how the dart-sized parts of the change from before to after went, in most of the
// cameras that see one: out, some went back to how the empty board looks (something taken away);
// in, some didn't (something put in, or moved there). A dart pulled out is out only, a dart landing
// in only, a dart moved from one spot to another both.
func (d *Detector) Parts(before, after, empty []*image.Gray) (out, in bool) {
	seen, outs, ins := 0, 0, 0
	for cam := range after {
		smallest := minDartBlob(after[cam])
		var o, n bool
		for _, blob := range blobs(before[cam], after[cam], d.regionOf(cam, after[cam]), d.Threshold, 4) {
			if len(blob) < smallest {
				break
			}
			same := 0
			for _, p := range blob {
				i := p.Y*after[cam].Stride + p.X
				if absDiff(after[cam].Pix[i], empty[cam].Pix[i]) <= d.Threshold {
					same++
				}
			}
			if same*10 > len(blob)*6 {
				o = true
			} else {
				n = true
			}
		}
		if o || n {
			seen++
		}
		if o {
			outs++
		}
		if n {
			ins++
		}
	}
	return outs*2 > seen, ins*2 > seen
}

// Why a visit is flagged (Event.Flag): something reached into the board mid-visit.
const (
	FlagHand  = "hand"  // a hand reached into the board and left without taking the darts out
	FlagMoved = "moved" // a dart already in the board moved, or one was put in, without a throw
)

// Intrusion judges a hand that reached into the board in a visit, once it has left: found is the
// board as the hand found it, now as it left it. "" is a takeout: the board is empty again, only
// lost darts, or differs from the empty board less than a third as much as from the one the hand
// found (the empty board, taken at the visit's start, drifts: a finished takeout on the owner's
// board was 0.12 of the way; one dart of one moved is about 0.5, more darts nearer 1). Otherwise the
// flag: FlagMoved when the darts changed, FlagHand when nothing dart-sized did.
func (d *Detector) Intrusion(found, now, empty []*image.Gray) string {
	if d.Empty(empty, now) {
		return ""
	}
	out, in := d.Parts(found, now, empty)
	switch {
	case out && !in, 3*d.Changed(empty, now) < d.Changed(found, now):
		return ""
	case out || in:
		return FlagMoved
	}
	return FlagHand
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

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}
