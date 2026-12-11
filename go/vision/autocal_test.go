package vision

import (
	"math"
	"math/rand/v2"
	"testing"
)

// How far h puts the board from where the true camera does, in pixels, over the playing area.
func errorAgainst(h Homography, truth func(Point) Point) float64 {
	var worst float64
	for r := 0.1; r <= 1; r += 0.1 {
		for a := 0.0; a < 2*math.Pi; a += math.Pi / 12 {
			p := Point{r * math.Cos(a), r * math.Sin(a)}
			q, want := h.Apply(p), truth(p)
			worst = math.Max(worst, math.Hypot(q.X-want.X, q.Y-want.Y))
		}
	}
	return worst
}

// Sloppy clicks (up to 4 px off) refined on the board's own edges land within a pixel or so of the
// true camera, much closer than the clicks alone.
func TestRefineFitsTheBoardsEdges(t *testing.T) {
	rng := rand.New(rand.NewPCG(61, 62))
	for _, cam := range SynthRig(1280, 720) {
		img := cam.Render(nil, 1, 2, rng)
		var clicks []Point
		for _, p := range CalibrationPoints() {
			q := cam.Board.Apply(p)
			clicks = append(clicks, Point{q.X + (rng.Float64()*2-1)*4, q.Y + (rng.Float64()*2-1)*4})
		}
		cc, err := Calibrate("cam", clicks)
		if err != nil {
			t.Fatal(err)
		}
		refined, stats, err := Refine(img, cc.Board, StandardRings)
		if err != nil {
			t.Fatal(err)
		}
		before, after := errorAgainst(cc.Board, cam.Project), errorAgainst(refined, cam.Project)
		t.Logf("clicks: worst %.2f px off; refined on %d edge points (fit %.2f px): worst %.2f px off", before, stats.Points, stats.ErrorPx, after)
		if after > 1.5 || after > before/2 {
			t.Errorf("refined %.2f px off, clicks alone %.2f px", after, before)
		}
	}
}

// A camera at width×height looking at the board: the double ring s pixels across at its widest,
// squashed by squash along the camera's view, perspective p (the near side larger), the bull at
// (cx, cy) and the board turned by turn.
func posed(s, squash, p, cx, cy, turn, k1 float64) *SynthCamera {
	c, sn := math.Cos(turn), math.Sin(turn)
	rot := Homography{c, -sn, 0, sn, c, 0, 0, 0, 1}
	persp := Homography{s, 0, cx, 0, -squash * s, cy, 0, p, 1}
	return &SynthCamera{Board: mul(persp, rot), Width: 1280, Height: 720, Lean: Point{0.35, -0.94}, K1: k1, Rings: StandardRings}
}

// One click on the 20's bed: the board found and fitted to within a pixel or so of the true
// camera, over the rig's cameras, other poses, exposure, noise and some lens distortion; a click off
// the 20, or a lens no homography can follow, fails with an error instead of a wrong calibration.
func TestAutoCalibrateFromAClickOnThe20(t *testing.T) {
	rig := SynthRig(1280, 720)
	cases := []struct {
		name        string
		cam         *SynthCamera
		gain, noise float64
		click       Point // on the board, where the click is
		wantErr     bool
	}{
		{"rig 0", rig[0], 1, 2, Point{0.03, 0.78}, false},
		{"rig 1", rig[1], 1, 2, Point{0.03, 0.78}, false},
		{"rig 2", rig[2], 1, 2, Point{0.03, 0.78}, false},
		{"near the edge of the 20's bed", rig[0], 1, 2, Point{0.055, 0.45}, false},
		{"small and off centre", posed(200, 0.8, 0.1, 420, 300, 0.4, 0), 1, 2, Point{0, 0.8}, false},
		{"steep, strong perspective", posed(330, 0.55, 0.35, 640, 380, -1.2, 0), 1, 2, Point{0, 0.8}, false},
		{"dark exposure", rig[1], 0.55, 2, Point{0, 0.8}, false},
		{"bright exposure", rig[2], 1.3, 2, Point{0, 0.8}, false},
		{"noisy", rig[0], 1, 8, Point{0, 0.8}, false},
		{"slight barrel distortion", posed(300, 0.75, 0.2, 600, 360, 2, -0.02), 1, 2, Point{0, 0.8}, false},
		{"strong barrel distortion", posed(300, 0.75, 0.2, 600, 360, 2, -0.15), 1, 2, Point{0, 0.8}, true},
		{"click on the 1", rig[0], 1, 2, Point{0.28, 0.72}, true},
		{"click on the 5", rig[0], 1, 2, Point{-0.28, 0.72}, true},
	}
	rng := rand.New(rand.NewPCG(71, 72))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img := tc.cam.Render(nil, tc.gain, tc.noise, rng)
			h, stats, err := AutoCalibrate(img, tc.cam.Project(tc.click), StandardRings)
			if tc.wantErr {
				if err == nil {
					t.Errorf("calibrated (fit %.2f px, worst %.2f px off) where it should have refused", stats.ErrorPx, errorAgainst(h, tc.cam.Project))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			off := errorAgainst(h, tc.cam.Project)
			t.Logf("%d edge points, fit %.2f px, worst %.2f px off", stats.Points, stats.ErrorPx, off)
			if off > 1.5 {
				t.Errorf("%.2f px off", off)
			}
		})
	}
}

// No board at all: an error, not a calibration.
func TestAutoCalibrateNeedsABoard(t *testing.T) {
	rng := rand.New(rand.NewPCG(73, 74))
	img := SynthRig(1280, 720)[0].Render(nil, 1, 2, rng)
	for i := range img.Pix {
		img.Pix[i] = uint8(100 + rng.IntN(20))
	}
	if _, _, err := AutoCalibrate(img, Point{640, 200}, StandardRings); err == nil {
		t.Error("calibrated an image with no board in it")
	}
}

// A click off the board (here the image's corner) gives the rotation nothing: refused, whatever
// bed the direction it points in happens to cross.
func TestAutoCalibrateNeedsTheClickOnTheBoard(t *testing.T) {
	rng := rand.New(rand.NewPCG(75, 76))
	for i, cam := range SynthRig(1280, 720) {
		img := cam.Render(nil, 1, 2, rng)
		for _, click := range []Point{{0, 0}, {1279, 0}, {0, 719}, {1279, 719}} {
			if _, stats, err := AutoCalibrate(img, click, StandardRings); err == nil {
				t.Errorf("camera %d: calibrated (fit %.2f px) from a click at %v", i, stats.ErrorPx, click)
			}
		}
	}
}

func TestRefineNeedsABoard(t *testing.T) {
	rng := rand.New(rand.NewPCG(63, 64))
	cam := SynthRig(640, 360)[0]
	blank := cam.Render(nil, 1, 2, rng)
	for i := range blank.Pix {
		blank.Pix[i] = 128
	}
	if _, _, err := Refine(blank, cam.Board, StandardRings); err == nil {
		t.Error("refined on an image with no board in it")
	}
}
