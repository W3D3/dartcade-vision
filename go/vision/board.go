// Package vision is dart detection from the board's cameras: cameras in, the board's events out.
package vision

import (
	"fmt"
	"math"
)

// Point is a position on the board plane in board units: y up, the bull at the origin, r = 1 at
// the outer double wire.
type Point struct{ X, Y float64 }

// Rings is a board's ring wires as radii in board units, the outer double wire being 1: the inner
// bull's, the outer bull's, the treble's inner and outer, and the double's inner. Boards differ by a
// few millimetres from the regulation sizes (the owner's treble wires sit at 96.6 and 107.1 mm, not 99
// and 107), and scoring by the wrong ones puts darts by a ring in the wrong bed, so each board's are
// measured (by dartcade-vision) and kept with its calibration.
type Rings struct {
	Bull50 float64 `json:"bull50"`
	Bull25 float64 `json:"bull25"`
	Single float64 `json:"single"` // inner single to treble
	Treble float64 `json:"treble"`
	Outer  float64 `json:"outer"` // outer single to double
}

// StandardRings are the regulation board's.
var StandardRings = Rings{Bull50: 0.037, Bull25: 0.094, Single: 0.582, Treble: 0.629, Outer: 0.953}

// radii is every wire circle, innermost first, the outer double wire last.
func (rs Rings) radii() []float64 {
	return []float64{rs.Bull50, rs.Bull25, rs.Single, rs.Treble, rs.Outer, 1}
}

// ring is whether radius r is on the treble or double ring.
func (rs Rings) ring(r float64) bool {
	return r > rs.Single && r <= rs.Treble || r > rs.Outer && r <= 1
}

// half is half a segment's angle.
const half = math.Pi / 20

var segs = [20]int{20, 1, 18, 4, 13, 6, 10, 15, 2, 17, 3, 19, 7, 16, 8, 11, 14, 9, 12, 5}

// numberAt is the number of the segment p's angle falls in.
func numberAt(p Point) int {
	cw := math.Mod(math.Pi/2-math.Atan2(p.Y, p.X)+2*math.Pi, 2*math.Pi)
	return segs[int(math.Round(cw/(2*half)))%20]
}

// Segment is a scored segment: its name (Bull, 25, S20, T20, D20, M20 for a miss beside the 20),
// number, bed and multiplier.
type Segment struct {
	Name       string `json:"name"`
	Number     int    `json:"number"`
	Bed        string `json:"bed"` // Outside, SingleInner, SingleOuter, Single, Triple, Double
	Multiplier int    `json:"multiplier"`
}

// SegmentAt is the segment under p (a near miss is M<n>).
func (rs Rings) SegmentAt(p Point) Segment {
	r, num := math.Hypot(p.X, p.Y), numberAt(p)
	switch {
	case r <= rs.Bull50:
		return Segment{Name: "Bull", Number: 50, Bed: "Double", Multiplier: 1}
	case r <= rs.Bull25:
		return Segment{Name: "25", Number: 25, Bed: "Single", Multiplier: 1}
	case r > 1:
		return Segment{Name: fmt.Sprintf("M%d", num), Number: num, Bed: "Outside", Multiplier: 0}
	case r > rs.Outer:
		return Segment{Name: fmt.Sprintf("D%d", num), Number: num, Bed: "Double", Multiplier: 2}
	case r > rs.Single && r <= rs.Treble:
		return Segment{Name: fmt.Sprintf("T%d", num), Number: num, Bed: "Triple", Multiplier: 3}
	case r <= rs.Single:
		return Segment{Name: fmt.Sprintf("S%d", num), Number: num, Bed: "SingleInner", Multiplier: 1}
	default:
		return Segment{Name: fmt.Sprintf("S%d", num), Number: num, Bed: "SingleOuter", Multiplier: 1}
	}
}

// Dart is a dart that landed: its segment, its score and its tip. A bounce-out (Bounced) is a dart
// of the visit too, with no tip.
type Dart struct {
	Segment Segment `json:"segment"`
	Score   int     `json:"score"`
	Tip     Point   `json:"tip"`
	Bounced bool    `json:"bounced,omitempty"`
}

// BounceOut is a dart that hit the board and fell out: a miss that scores nothing.
var BounceOut = Dart{Segment: Segment{Name: "Miss", Bed: "Outside"}, Bounced: true}

// DartAt is the dart that landed at p.
func (rs Rings) DartAt(p Point) Dart {
	seg := rs.SegmentAt(p)
	return Dart{Segment: seg, Score: seg.Number * seg.Multiplier, Tip: p}
}

// CalibrationPoints are what a person clicks on each camera view: where the outer double wire
// crosses the wires at 20|1, 6|10, 3|19 and 11|14 (about 90° apart, which fix the homography),
// then the bull's centre (one point more than needed, so the fit has an error to report).
func CalibrationPoints() []Point {
	ps := make([]Point, 0, 5)
	for _, i := range [4]int{0, 5, 10, 15} { // the board-order index of 20, 6, 3, 11
		a := math.Pi/2 - float64(i)*2*half - half
		ps = append(ps, Point{math.Cos(a), math.Sin(a)})
	}
	return append(ps, Point{})
}
