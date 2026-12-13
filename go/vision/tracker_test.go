package vision

import (
	"fmt"
	"image"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// A change the detector can't score (here, one only one camera sees) is still a change of the
// board: the tracker reports it (a dataset wants the darts the detector missed most of all), and the
// next dart is measured against the board with it in.
func TestTrackerReportsChangesItCannotScore(t *testing.T) {
	rng := rand.New(rand.NewPCG(31, 32))
	rig := SynthRig(640, 360)
	det, _ := NewDetector(calibrations(rig), StandardRings, "")
	hidden, t20 := SynthDart{Tip: Point{0.3, -0.3}}, SynthDart{Tip: Point{0.02, 0.6}}
	det.Locator = func(before, after, _ []*image.Gray) (Point, []Sighting, Outcome) {
		if det.Unseen(before, after) > 0 { // every camera must see it
			return t20.Tip, nil, Nothing
		}
		return t20.Tip, nil, Landed
	}
	tr := NewTracker(det)
	tr.MotionShare = 0.00005 // one camera's dart is a small share of three cameras' board

	type change struct {
		index int
		found bool
		seg   string
	}
	var got []change
	var befores, afters [][]*image.Gray
	tr.OnChange = func(index int, before, after []*image.Gray, tip Point, _ []Sighting, found bool, _ []Shot) {
		got = append(got, change{index, found, StandardRings.SegmentAt(tip).Name})
		befores, afters = append(befores, before), append(afters, after)
	}
	at := time.Unix(0, 0)
	var scored []string
	step := func(views []*image.Gray) {
		for range 4 {
			at = at.Add(time.Second / 15)
			for _, e := range tr.Step(Shot{At: at, View: views}) {
				if e.Kind == DartDetected {
					scored = append(scored, e.Dart.Segment.Name)
				}
			}
		}
	}
	step(render(rig, nil, rng))
	oneCam := render(rig, nil, rng)
	oneCam[1] = rig[1].Render([]SynthDart{hidden}, 1, 2, rng)
	step(oneCam)
	for range 4 { // more than LateFor on: the other cameras never see it
		step(oneCam)
	}
	both := render(rig, []SynthDart{t20}, rng)
	both[1] = rig[1].Render([]SynthDart{hidden, t20}, 1, 2, rng)
	step(both)
	if len(got) != 2 || got[0].index != 0 || got[0].found || got[1] != (change{0, true, "T20"}) {
		t.Errorf("changes %+v", got)
	}
	if len(scored) != 1 || scored[0] != "T20" {
		t.Errorf("dart.detected for %v, want only the T20", scored)
	}
	if len(got) == 2 && befores[1][1] != afters[0][1] {
		t.Error("the T20 wasn't measured against the board with the unscored change in it")
	}
}

// A dart flying close past a camera fills much of its view for a shot: that is no takeout, and the
// dart it becomes is scored (the owner's third dart was lost this way).
func TestTrackerTellsAPassingDartFromAHand(t *testing.T) {
	rng := rand.New(rand.NewPCG(33, 34))
	rig := SynthRig(640, 360)
	det := newDetector(t, rig)
	tr := NewTracker(det)
	var kinds []string
	at := time.Unix(0, 0)
	step := func(n int, views func() []*image.Gray) {
		for range n {
			at = at.Add(time.Second / 15)
			for _, e := range tr.Step(Shot{At: at, View: views()}) {
				kinds = append(kinds, e.Kind)
			}
		}
	}
	t20, s20 := SynthDart{Tip: Point{0.02, 0.6}}, SynthDart{Tip: Point{-0.05, 0.4}}
	step(4, func() []*image.Gray { return render(rig, nil, rng) })
	step(4, func() []*image.Gray { return render(rig, []SynthDart{t20}, rng) })
	step(1, func() []*image.Gray { // the next dart in flight, right in front of camera 0
		views := render(rig, []SynthDart{t20}, rng)
		views[0] = rig[0].RenderHand([]SynthDart{t20}, rng)
		return views
	})
	step(4, func() []*image.Gray { return render(rig, []SynthDart{t20, s20}, rng) })
	want := "[visit.opened dart.detected dart.detected]"
	if fmt.Sprint(kinds) != want {
		t.Errorf("events %v, want %s", kinds, want)
	}
}

// Darts pulled out one at a time, with no hand big enough to see: the first one out is the takeout
// starting, not a dart; the board is empty again only when the last one is out.
func TestTrackerTakeoutDartByDart(t *testing.T) {
	rng := rand.New(rand.NewPCG(35, 36))
	rig := SynthRig(640, 360)
	det := newDetector(t, rig)
	tr := NewTracker(det)
	var kinds []string
	at := time.Unix(0, 0)
	step := func(darts ...SynthDart) {
		for range 4 {
			at = at.Add(time.Second / 15)
			for _, e := range tr.Step(Shot{At: at, View: render(rig, darts, rng)}) {
				kinds = append(kinds, e.Kind)
			}
		}
	}
	a, b := SynthDart{Tip: Point{0.02, 0.6}}, SynthDart{Tip: Point{-0.4, -0.3}}
	step()
	step(a)
	step(a, b)
	step(b) // a pulled out
	if want := "[visit.opened dart.detected dart.detected takeout.started]"; fmt.Sprint(kinds) != want {
		t.Errorf("after the first dart out: %v, want %s", kinds, want)
	}
	step() // b pulled out
	if kinds[len(kinds)-1] != "takeout.finished" {
		t.Errorf("after the last dart out: %v", kinds)
	}
}

// Each change comes with its clip: from the two still shots before the motion, through the impact,
// to the shot it settled on.
func TestTrackerKeepsTheClipOfAChange(t *testing.T) {
	rng := rand.New(rand.NewPCG(37, 38))
	rig := SynthRig(320, 180)
	det := newDetector(t, rig)
	tr := NewTracker(det)
	tr.MotionShare = 0.0005 // at 320×180 a dart is a smaller share of the board than at 720p
	var clip []Shot
	tr.OnChange = func(_ int, _, _ []*image.Gray, _ Point, _ []Sighting, _ bool, c []Shot) { clip = c }
	at := time.Unix(0, 0)
	var impact time.Time
	for i := range 20 {
		var darts []SynthDart
		if i >= 8 {
			darts = []SynthDart{{Tip: Point{0.02, 0.6}}}
		}
		at = at.Add(time.Second / 30)
		if i == 8 {
			impact = at
		}
		tr.Step(Shot{At: at, View: render(rig, darts, rng)})
	}
	if len(clip) < 8 || !clip[2].At.Equal(impact) || clip[len(clip)-1].At.Sub(impact) < tr.SettleFor {
		t.Fatalf("clip of %d shots, impact at shot %v", len(clip), func() []int64 {
			var ms []int64
			for _, s := range clip {
				ms = append(ms, s.At.Sub(impact).Milliseconds())
			}
			return ms
		}())
	}
}

// The reference was taken with someone in view (calibrating, say); once they've gone the board is
// a takeout's worth away from it, still, with nothing in play. That must not block every dart: the
// board as it is becomes the empty board, and darts score again.
func TestTrackerRetakesAStaleEmptyBoard(t *testing.T) {
	rng := rand.New(rand.NewPCG(39, 40))
	rig := SynthRig(640, 360)
	det := newDetector(t, rig)
	tr := NewTracker(det)
	var kinds []string
	at := time.Unix(0, 0)
	step := func(n int, views func() []*image.Gray) {
		for range n {
			at = at.Add(time.Second / 15)
			for _, e := range tr.Step(Shot{At: at, View: views()}) {
				kinds = append(kinds, e.Kind)
			}
		}
	}
	person := func() []*image.Gray {
		views := render(rig, nil, rng)
		for i, c := range rig {
			views[i] = c.RenderHand(nil, rng)
		}
		return views
	}
	step(5, person)                                                // the "empty" board, with someone in front of it
	step(6, func() []*image.Gray { return render(rig, nil, rng) }) // they step away
	step(5, func() []*image.Gray { return render(rig, []SynthDart{{Tip: Point{0.02, 0.6}}}, rng) })
	if want := "[visit.opened dart.detected]"; fmt.Sprint(kinds) != want {
		t.Errorf("events %v, want %s", kinds, want)
	}
}

// A bounce-out lying on the surround never leaves with the darts: once the board has been still
// for GiveUpAfter, the takeout ends with it there, and the next visit scores.
func TestTrackerTakeoutGivesUpOnWhatStays(t *testing.T) {
	rng := rand.New(rand.NewPCG(41, 42))
	rig := SynthRig(640, 360)
	det := newDetector(t, rig)
	tr := NewTracker(det)
	var kinds []string
	at := time.Unix(0, 0)
	step := func(n int, darts ...SynthDart) {
		for range n {
			at = at.Add(time.Second / 15)
			for _, e := range tr.Step(Shot{At: at, View: render(rig, darts, rng)}) {
				kinds = append(kinds, e.Kind)
			}
		}
	}
	a, bounced := SynthDart{Tip: Point{0.02, 0.6}}, SynthDart{Tip: Point{0.3, -1.25}} // on the surround, below the board
	step(5)
	step(5, a)
	step(5, bounced) // a pulled out; the bounce-out stays
	if kinds[len(kinds)-1] != "takeout.started" {
		t.Fatalf("events %v", kinds)
	}
	step(15*5, bounced) // five seconds, nobody touches it
	if kinds[len(kinds)-1] != "takeout.finished" {
		t.Fatalf("still in takeout: %v", kinds)
	}
	step(5, bounced, SynthDart{Tip: Point{-0.4, 0.3}})
	if kinds[len(kinds)-1] != "dart.detected" {
		t.Errorf("the next dart: %v", kinds)
	}
}

// A camera running behind shows the dart half a second after the others: the dart is scored once,
// from all three cameras, not twice (the owner's phantom S19).
func TestTrackerWaitsForALateCamera(t *testing.T) {
	rng := rand.New(rand.NewPCG(43, 44))
	rig := SynthRig(640, 360)
	det := newDetector(t, rig)
	tr := NewTracker(det)
	tr.MotionShare = 0.0005 // at 640×360 a dart in two cameras is a smaller share than at 720p
	var seen [][]Sighting
	tr.OnChange = func(_ int, _, _ []*image.Gray, _ Point, s []Sighting, found bool, _ []Shot) {
		if found {
			seen = append(seen, s)
		}
	}
	at := time.Unix(0, 0)
	step := func(n int, views func() []*image.Gray) {
		for range n {
			at = at.Add(time.Second / 30)
			tr.Step(Shot{At: at, View: views()})
		}
	}
	dart := []SynthDart{{Tip: Point{0.3, 0.3}}}
	step(10, func() []*image.Gray { return render(rig, nil, rng) })
	step(15, func() []*image.Gray { // camera 0 still shows the board without it, 0.5 s
		views := render(rig, dart, rng)
		views[0] = rig[0].Render(nil, 1, 2, rng)
		return views
	})
	step(15, func() []*image.Gray { return render(rig, dart, rng) })
	if len(seen) != 1 || len(seen[0]) != 3 {
		t.Errorf("%d darts scored, sightings %v", len(seen), seen)
	}
}

func TestAverageOfStillShots(t *testing.T) {
	shot := func(vals ...uint8) Shot {
		g := image.NewGray(image.Rect(0, 0, len(vals), 1))
		copy(g.Pix, vals)
		return Shot{View: []*image.Gray{g}}
	}
	got := Average([]Shot{shot(10, 0, 255), shot(20, 1, 255), shot(31, 1, 254)})[0].Pix
	if want := []uint8{20, 1, 255}; !slices.Equal(got, want) { // 61/3, 2/3, 764/3 rounded
		t.Errorf("average %v, want %v", got, want)
	}
	one := shot(7, 8)
	if Average([]Shot{one})[0] != one.View[0] {
		t.Error("a single shot should be passed through")
	}
}

// A camera running behind past LateFor: the dart is scored from the others, and when the late camera
// shows it, alone, that is the same dart (the owner's phantom S17 with the Rust detector, which
// scores a dart one camera sees). A dart elsewhere seen by that camera alone still counts.
func TestTrackerScoresADartOnceWhenACameraIsVeryLate(t *testing.T) {
	rng := rand.New(rand.NewPCG(45, 46))
	rig := SynthRig(640, 360)
	det, _ := NewDetector(calibrations(rig), StandardRings, "")
	tip := Point{0.3, 0.3}
	answers := [][]int{{1, 2}, {0}, {0}}
	det.Locator = func(_, _, _ []*image.Gray) (Point, []Sighting, Outcome) {
		var seen []Sighting
		for _, cam := range answers[0] {
			seen = append(seen, Sighting{Cam: cam, Tip: tip})
		}
		answers = answers[1:]
		return tip, seen, Landed
	}
	tr := NewTracker(det)
	tr.MotionShare = 0.00005 // one camera's dart is a small share of three cameras' board
	var found []bool
	tr.OnChange = func(_ int, _, _ []*image.Gray, _ Point, _ []Sighting, ok bool, _ []Shot) { found = append(found, ok) }
	at := time.Unix(0, 0)
	step := func(n int, views func() []*image.Gray) {
		for range n {
			at = at.Add(time.Second / 30)
			tr.Step(Shot{At: at, View: views()})
		}
	}
	dart, far := []SynthDart{{Tip: tip}}, []SynthDart{{Tip: tip}, {Tip: Point{-0.4, 0.2}}}
	step(10, func() []*image.Gray { return render(rig, nil, rng) })
	step(45, func() []*image.Gray { // camera 0 still shows the board without it, 1.5 s
		views := render(rig, dart, rng)
		views[0] = rig[0].Render(nil, 1, 2, rng)
		return views
	})
	step(45, func() []*image.Gray { return render(rig, dart, rng) }) // the others don't change: LateFor again
	if !slices.Equal(found, []bool{true, false}) {
		t.Fatalf("changes found %v, want the dart once", found)
	}
	tip = Point{-0.4, 0.2}
	step(45, func() []*image.Gray {
		views := render(rig, dart, rng)
		views[0] = rig[0].Render(far, 1, 2, rng)
		return views
	})
	if !slices.Equal(found, []bool{true, false, true}) {
		t.Errorf("changes found %v, want a dart elsewhere scored", found)
	}
}

// The same late camera, when it can't find the tip in its own view: the binary answers bounce, and
// that is still the last dart reaching it, not a bounce-out taking the next dart's place.
func TestTrackerTakesALateCamerasBounceForTheLastDart(t *testing.T) {
	rng := rand.New(rand.NewPCG(49, 50))
	rig := SynthRig(640, 360)
	det, _ := NewDetector(calibrations(rig), StandardRings, "")
	tip := Point{0.3, 0.3}
	answers := []Outcome{Landed, Bounced}
	det.Locator = func(_, _, _ []*image.Gray) (Point, []Sighting, Outcome) {
		found := answers[0]
		answers = answers[1:]
		if found == Bounced {
			return Point{}, nil, Bounced
		}
		return tip, []Sighting{{Cam: 1, Tip: tip}, {Cam: 2, Tip: tip}}, Landed
	}
	tr := NewTracker(det)
	tr.MotionShare = 0.00005
	var darts []string
	at := time.Unix(0, 0)
	step := func(n int, views func() []*image.Gray) {
		for range n {
			at = at.Add(time.Second / 30)
			for _, e := range tr.Step(Shot{At: at, View: views()}) {
				if e.Kind == DartDetected {
					darts = append(darts, e.Dart.Segment.Name)
				}
			}
		}
	}
	dart := []SynthDart{{Tip: tip}}
	step(10, func() []*image.Gray { return render(rig, nil, rng) })
	step(45, func() []*image.Gray {
		views := render(rig, dart, rng)
		views[0] = rig[0].Render(nil, 1, 2, rng)
		return views
	})
	step(45, func() []*image.Gray { return render(rig, dart, rng) })
	if len(answers) != 0 {
		t.Fatalf("the late camera's change was never located")
	}
	if !slices.Equal(darts, []string{StandardRings.SegmentAt(tip).Name}) {
		t.Errorf("darts %v, want the one dart and no bounce-out", darts)
	}
}

// A dart that hits the board and falls out is a dart of the visit that scores nothing: the binary
// answers bounce, and the next dart is the visit's second.
func TestTrackerCountsABounceOut(t *testing.T) {
	rng := rand.New(rand.NewPCG(47, 48))
	rig := SynthRig(640, 360)
	det, _ := NewDetector(calibrations(rig), StandardRings, "")
	t20 := SynthDart{Tip: Point{0.02, 0.6}}
	answers := []Outcome{Bounced, Landed}
	det.Locator = func(_, _, _ []*image.Gray) (Point, []Sighting, Outcome) {
		found := answers[0]
		answers = answers[1:]
		return t20.Tip, []Sighting{{Cam: 0, Tip: t20.Tip}, {Cam: 1, Tip: t20.Tip}, {Cam: 2, Tip: t20.Tip}}, found
	}
	tr := NewTracker(det)
	var got []string
	at := time.Unix(0, 0)
	step := func(darts ...SynthDart) {
		for range 4 {
			at = at.Add(time.Second / 15)
			for _, e := range tr.Step(Shot{At: at, View: render(rig, darts, rng)}) {
				s := e.Kind
				if e.Kind == DartDetected {
					s += fmt.Sprintf(" %d %s %d %v", e.Index, e.Dart.Segment.Name, e.Dart.Score, e.Dart.Bounced)
				}
				got = append(got, s)
			}
		}
	}
	step()
	step(SynthDart{Tip: Point{-0.4, -0.3}}) // what the bounce-out left changed
	step(SynthDart{Tip: Point{-0.4, -0.3}}, t20)
	want := []string{"visit.opened", "dart.detected 0 Miss 0 true", "dart.detected 1 T20 60 false"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("events %q, want %q", got, want)
	}
}

// cheatRig is a tracker over a synthetic board whose events are kept as text (a flag with its
// reason and the darts scored before it), and step, which shows it n shots of views at 15 a second.
func cheatRig(t *testing.T, seed uint64) (rig []*SynthCamera, rng *rand.Rand, kinds *[]string, step func(n int, views func() []*image.Gray)) {
	rng = rand.New(rand.NewPCG(seed, seed+1))
	rig = SynthRig(640, 360)
	tr := NewTracker(newDetector(t, rig))
	kinds = &[]string{}
	at := time.Unix(0, 0)
	step = func(n int, views func() []*image.Gray) {
		for range n {
			at = at.Add(time.Second / 15)
			for _, e := range tr.Step(Shot{At: at, View: views()}) {
				s := e.Kind
				if e.Kind == VisitFlagged {
					s += fmt.Sprintf(" %s after %d", e.Flag, e.Index)
				}
				*kinds = append(*kinds, s)
			}
		}
	}
	return rig, rng, kinds, step
}

func hand(rig []*SynthCamera, darts []SynthDart, rng *rand.Rand) []*image.Gray {
	views := make([]*image.Gray, len(rig))
	for i, c := range rig {
		views[i] = c.RenderHand(darts, rng)
	}
	return views
}

// Three darts and the hand that pulls them: nothing to flag, before the takeout or after it.
func TestTrackerFlagsNothingInACleanVisit(t *testing.T) {
	rig, rng, kinds, step := cheatRig(t, 51)
	a, b, c := SynthDart{Tip: Point{0.02, 0.6}}, SynthDart{Tip: Point{-0.4, -0.3}, Turn: 0.2}, SynthDart{Tip: Point{0.5, 0.2}, Turn: -0.2}
	step(5, func() []*image.Gray { return render(rig, nil, rng) })
	step(5, func() []*image.Gray { return render(rig, []SynthDart{a}, rng) })
	step(5, func() []*image.Gray { return render(rig, []SynthDart{a, b}, rng) })
	step(5, func() []*image.Gray { return render(rig, []SynthDart{a, b, c}, rng) })
	if want := "[visit.opened dart.detected dart.detected dart.detected]"; fmt.Sprint(*kinds) != want {
		t.Fatalf("the visit: %v, want %s", *kinds, want)
	}
	step(6, func() []*image.Gray { return hand(rig, []SynthDart{a, b, c}, rng) })
	step(6, func() []*image.Gray { return hand(rig, nil, rng) })
	step(15*5, func() []*image.Gray { return render(rig, nil, rng) })
	if want := "[visit.opened dart.detected dart.detected dart.detected takeout.started takeout.finished]"; fmt.Sprint(*kinds) != want {
		t.Errorf("the takeout: %v, want %s", *kinds, want)
	}
}

// A hand reaches in after the first dart and leaves it as it was: no takeout, so the visit is
// flagged when the takeout it started gives up.
func TestTrackerFlagsAHandMidVisit(t *testing.T) {
	rig, rng, kinds, step := cheatRig(t, 53)
	a := SynthDart{Tip: Point{0.02, 0.6}}
	step(5, func() []*image.Gray { return render(rig, nil, rng) })
	step(5, func() []*image.Gray { return render(rig, []SynthDart{a}, rng) })
	step(8, func() []*image.Gray { return hand(rig, []SynthDart{a}, rng) })
	step(15*5, func() []*image.Gray { return render(rig, []SynthDart{a}, rng) })
	if want := "[visit.opened dart.detected takeout.started visit.flagged hand after 1 takeout.finished]"; fmt.Sprint(*kinds) != want {
		t.Errorf("events %v, want %s", *kinds, want)
	}
}

// A hand reaches in after two darts and moves the S20 into the treble: flagged as a dart that moved.
func TestTrackerFlagsADartMovedByHand(t *testing.T) {
	rig, rng, kinds, step := cheatRig(t, 55)
	s20, t20, b := SynthDart{Tip: Point{0.02, 0.4}}, SynthDart{Tip: Point{0.02, 0.6}}, SynthDart{Tip: Point{-0.4, -0.3}, Turn: 0.2}
	step(5, func() []*image.Gray { return render(rig, nil, rng) })
	step(5, func() []*image.Gray { return render(rig, []SynthDart{s20}, rng) })
	step(5, func() []*image.Gray { return render(rig, []SynthDart{s20, b}, rng) })
	step(8, func() []*image.Gray { return hand(rig, []SynthDart{b}, rng) })
	step(15*5, func() []*image.Gray { return render(rig, []SynthDart{t20, b}, rng) })
	if want := "[visit.opened dart.detected dart.detected takeout.started visit.flagged moved after 2 takeout.finished]"; fmt.Sprint(*kinds) != want {
		t.Errorf("events %v, want %s", *kinds, want)
	}
}

// A scored dart moves to another bed with no hand in view (a finger, a stick): the change both
// bares the board where it was and covers it elsewhere. Flagged, at once or, when the change looks
// like a dart pulled out, when the takeout it starts gives up.
func TestTrackerFlagsADartThatMovedInOneChange(t *testing.T) {
	rig, rng, kinds, step := cheatRig(t, 57)
	s20, t20, b := SynthDart{Tip: Point{0.02, 0.4}}, SynthDart{Tip: Point{0.02, 0.6}}, SynthDart{Tip: Point{-0.4, -0.3}, Turn: 0.2}
	step(5, func() []*image.Gray { return render(rig, nil, rng) })
	step(5, func() []*image.Gray { return render(rig, []SynthDart{s20}, rng) })
	step(5, func() []*image.Gray { return render(rig, []SynthDart{s20, b}, rng) })
	step(15*5, func() []*image.Gray { return render(rig, []SynthDart{t20, b}, rng) })
	if !slices.Contains(*kinds, "visit.flagged moved after 2") {
		t.Errorf("events %v, want visit.flagged moved after 2", *kinds)
	}
}
