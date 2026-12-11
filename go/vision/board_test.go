package vision

import (
	"math"
	"testing"
)

// A point in each kind of bed, and either side of the wires that matter most.
func TestSegmentAt(t *testing.T) {
	for _, c := range []struct {
		p    Point
		want string
	}{
		{Point{0, 0}, "Bull"}, {Point{0.05, 0}, "25"}, {Point{0, 0.3}, "S20"}, {Point{0, 0.6}, "T20"},
		{Point{0, 0.98}, "D20"}, {Point{0, 1.05}, "M20"}, {Point{0.6, 0}, "T6"}, {Point{-0.6, 0}, "T11"},
		{Point{0, -0.6}, "T3"}, {Point{0, 0.58}, "S20"}, {Point{0, 0.63}, "S20"}, {Point{0, 0.954}, "D20"},
		{Point{0.3 * math.Sin(0.1), 0.3 * math.Cos(0.1)}, "S20"}, {Point{0.3 * math.Sin(0.2), 0.3 * math.Cos(0.2)}, "S1"},
	} {
		if got := StandardRings.SegmentAt(c.p).Name; got != c.want {
			t.Errorf("SegmentAt(%v) = %s, want %s", c.p, got, c.want)
		}
	}
}

func TestDartAt(t *testing.T) {
	d := StandardRings.DartAt(Point{0, 0.6})
	if d.Segment.Name != "T20" || d.Score != 60 || d.Segment.Bed != "Triple" {
		t.Errorf("T20: %+v", d)
	}
	if in, out := StandardRings.SegmentAt(Point{0, 0.3}).Bed, StandardRings.SegmentAt(Point{0, 0.8}).Bed; in != "SingleInner" || out != "SingleOuter" {
		t.Errorf("singles: %s, %s", in, out)
	}
	if d.Tip != (Point{0, 0.6}) {
		t.Errorf("tip: %+v", d.Tip)
	}
	if bull := StandardRings.DartAt(Point{0.01, 0}); bull.Score != 50 {
		t.Errorf("bull: %+v", bull)
	}
	if miss := StandardRings.DartAt(Point{-1.05, 0}); miss.Score != 0 || miss.Segment.Name != "M11" {
		t.Errorf("miss: %+v", miss.Segment)
	}
}

func TestCalibrationPointsSitOnTheWires(t *testing.T) {
	ps := CalibrationPoints()
	if ps[4] != (Point{}) {
		t.Errorf("the fifth point is %v, want the bull", ps[4])
	}
	for i, want := range [][2]string{{"20", "1"}, {"6", "10"}, {"3", "19"}, {"11", "14"}} {
		p := ps[i]
		if r := math.Hypot(p.X, p.Y); math.Abs(r-1) > 1e-12 {
			t.Errorf("point %d at r=%v", i, r)
		}
		// A hair either way round the wire lands in the two segments it divides
		rot := func(a float64) Point {
			c, s := math.Cos(a), math.Sin(a)
			return Point{0.99 * (p.X*c - p.Y*s), 0.99 * (p.X*s + p.Y*c)}
		}
		if l, r := StandardRings.SegmentAt(rot(0.01)).Name, StandardRings.SegmentAt(rot(-0.01)).Name; l != "D"+want[0] || r != "D"+want[1] {
			t.Errorf("point %d divides %s|%s, want D%s|D%s", i, l, r, want[0], want[1])
		}
	}
}
