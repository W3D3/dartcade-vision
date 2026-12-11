package vision

import (
	"image"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// randomDart is a tip anywhere on the board (r ≤ 1, uniform by area) with its own lean.
func randomDart(rng *rand.Rand) SynthDart {
	r, a := math.Sqrt(rng.Float64()), rng.Float64()*2*math.Pi
	return SynthDart{Tip: Point{r * math.Cos(a), r * math.Sin(a)}, Turn: (rng.Float64() - 0.5) * 0.5}
}

func render(rig []*SynthCamera, darts []SynthDart, rng *rand.Rand) []*image.Gray {
	views := make([]*image.Gray, len(rig))
	for i, c := range rig {
		views[i] = c.Render(darts, 1, 2, rng)
	}
	return views
}

func calibrations(rig []*SynthCamera) []Homography {
	hs := make([]Homography, len(rig))
	for i, c := range rig {
		hs[i] = c.Board
	}
	return hs
}

// Synthetic only: says the geometry, blob and fusion logic work end to end, not how a real board
// does. Up to two darts already in the board, so the new one can be partly hidden.
func TestLocateOnSyntheticDarts(t *testing.T) {
	for _, size := range []struct{ w, h, n int }{{640, 360, 300}, {1280, 720, 30}} {
		rng := rand.New(rand.NewPCG(7, uint64(size.w)))
		rig := SynthRig(size.w, size.h)
		det, err := NewDetector(calibrations(rig), StandardRings)
		if err != nil {
			t.Fatal(err)
		}
		var errsMM []float64
		var spent time.Duration
		right, missed := 0, 0
		for trial := 0; trial < size.n; trial++ {
			board := make([]SynthDart, rng.IntN(3))
			for i := range board {
				board[i] = randomDart(rng)
			}
			dart := randomDart(rng)
			before, after := render(rig, board, rng), render(rig, append(board, dart), rng)
			start := time.Now()
			tip, _, ok := det.Locate(before, after, nil)
			spent += time.Since(start)
			if !ok {
				missed++
				continue
			}
			errsMM = append(errsMM, math.Hypot(tip.X-dart.Tip.X, tip.Y-dart.Tip.Y)*170)
			if StandardRings.SegmentAt(tip).Name == StandardRings.SegmentAt(dart.Tip).Name {
				right++
			}
		}
		slices.Sort(errsMM)
		p := func(q float64) float64 { return errsMM[int(q*float64(len(errsMM)-1))] }
		agree := float64(right) / float64(size.n)
		t.Logf("%dx%d, %d darts: segment right %.1f%%, not found %d, error median %.2f mm, p95 %.2f mm, max %.2f mm, Locate %.1f ms",
			size.w, size.h, size.n, 100*agree, missed, p(0.5), p(0.95), p(1), float64(spent.Microseconds())/1000/float64(size.n))
		if agree < 0.95 || p(0.5) > 2 {
			t.Errorf("worse than the synthetic baseline (95%% right, median under 2 mm)")
		}
	}
}

func TestLocateNeedsTwoCameras(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	rig := SynthRig(320, 180)
	det, _ := NewDetector(calibrations(rig), StandardRings)
	before := render(rig, nil, rng)
	after := slices.Clone(before)
	after[1] = rig[1].Render([]SynthDart{{Tip: Point{0, 0.6}}}, 1, 2, rng) // one camera sees a dart
	if _, seen, ok := det.Locate(before, after, nil); ok || len(seen) != 1 {
		t.Errorf("scored a dart only one camera saw (%d sightings)", len(seen))
	}
	if _, _, ok := det.Locate(before, render(rig, nil, rng), nil); ok {
		t.Error("scored a dart in sensor noise")
	}
}

func BenchmarkLocate720p(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 1))
	rig := SynthRig(1280, 720)
	det, _ := NewDetector(calibrations(rig), StandardRings)
	before, after := render(rig, nil, rng), render(rig, []SynthDart{{Tip: Point{0.2, 0.5}}}, rng)
	b.ResetTimer()
	for range b.N {
		det.Locate(before, after, nil)
	}
}

func TestAssessConfidence(t *testing.T) {
	cams := func(tips ...Point) []Sighting {
		var out []Sighting
		for i, c := range tips {
			out = append(out, Sighting{Cam: i, Tip: c})
		}
		return out
	}
	mm := func(x float64) float64 { return x / MMPerUnit }
	for _, c := range []struct {
		name string
		seen []Sighting
		want string
	}{
		{"three cameras together", cams(Point{0, 0.6}, Point{mm(2), 0.6}, Point{0, 0.6 + mm(2)}), Sure},
		{"two cameras together", cams(Point{0, 0.6}, Point{mm(1), 0.6}), Sure},
		{"together but on the treble's edge", cams(Point{0, 0.585}, Point{mm(1), 0.585}, Point{0, 0.585}), Likely},
		{"together but beside a radial wire", cams(Point{0.6 * math.Sin(0.15), 0.6 * math.Cos(0.15)}, Point{0.6 * math.Sin(0.15), 0.6 * math.Cos(0.15)}), Likely},
		{"one across the wire", cams(Point{0, 0.6}, Point{0, 0.6}, Point{0, 0.58 - mm(1)}), Likely},
		{"cameras far apart", cams(Point{0, 0.6}, Point{mm(25), 0.6}, Point{0, 0.6}), Unsure},
		{"no two in its segment", cams(Point{0.2, 0.55}, Point{-0.2, 0.55}, Point{0, 0.6}), Unsure},
	} {
		if _, got := StandardRings.Assess(c.seen[0].Tip, c.seen); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// The 13 that was a 4: one camera saw the whole dart, another a sliver beside an earlier dart.
// The sliver is left out; cameras that see a similar amount all stay.
func TestWithoutSlivers(t *testing.T) {
	whole, sliver := Sighting{Cam: 2, Area: 5263}, Sighting{Cam: 1, Area: 137}
	if got := withoutSlivers([]Sighting{sliver, whole}); len(got) != 1 || got[0].Cam != 2 {
		t.Errorf("kept %+v", got)
	}
	if got := withoutSlivers([]Sighting{{Cam: 0, Area: 800}, {Cam: 1, Area: 270}, {Cam: 2, Area: 3502}}); len(got) != 3 {
		t.Errorf("a small but sound view left out: %+v", got)
	}
}

// A camera stopping short puts the cameras' answer off the tip: the cameras' changes still overlap
// only at the tip, and overlapTip finds it from 15 mm away.
func TestOverlapTipFindsWhereTheCamerasMeet(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	rig := SynthRig(1280, 720)
	det, err := NewDetector(calibrations(rig), StandardRings)
	if err != nil {
		t.Fatal(err)
	}
	dart := randomDart(rng)
	before, after := render(rig, nil, rng), render(rig, []SynthDart{dart}, rng)
	start := Point{dart.Tip.X + 15/MMPerUnit, dart.Tip.Y}
	if got := det.overlapTip(before, after, start); dist(got, dart.Tip)*MMPerUnit > 3 {
		t.Errorf("found %v, the tip is %v: %.1f mm off", got, dart.Tip, dist(got, dart.Tip)*MMPerUnit)
	}
}

// A dart that knocks one already in the board: the two merge into one blob whose ends are the old
// dart's tip and a flight (6 mm off without the empty board). With the empty board they separate.
func TestLocateSeparatesAKnockedDart(t *testing.T) {
	rig := SynthRig(1280, 720)
	det, err := NewDetector(calibrations(rig), StandardRings)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(9, 9))
	old := SynthDart{Tip: Point{-0.35, -0.25}}
	knocked, dart := SynthDart{Tip: old.Tip, Turn: 0.2}, SynthDart{Tip: Point{-0.32, -0.25}, Turn: -0.2}
	empty, before, after := render(rig, nil, rng), render(rig, []SynthDart{old}, rng), render(rig, []SynthDart{knocked, dart}, rng)
	for _, c := range []struct {
		name  string
		empty []*image.Gray
	}{{"without the empty board", nil}, {"with it", empty}} {
		tip, _, ok := det.Locate(before, after, c.empty)
		t.Logf("%s: %.1f mm off, found %v", c.name, dist(tip, dart.Tip)*MMPerUnit, ok)
	}
	if tip, _, ok := det.Locate(before, after, empty); !ok || dist(tip, dart.Tip)*MMPerUnit > 3 {
		t.Errorf("found %v (%v), the new dart is at %v", tip, ok, dart.Tip)
	}
}
