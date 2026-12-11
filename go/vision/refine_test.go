package vision

import (
	"image"
	"math"
	"math/rand/v2"
	"testing"
)

// A board whose rings aren't the regulation sizes (the owner's, measured): FitRings finds them
// from the cameras, starting from the regulation sizes, and fits every camera to them.
func TestFitRingsMeasuresTheBoard(t *testing.T) {
	want := Rings{Bull50: 0.037, Bull25: 0.0949, Single: 0.5586, Treble: 0.6214, Outer: 0.9368}
	rig := SynthRig(1280, 720)
	var imgs []*image.Gray
	var homs []Homography
	for _, c := range rig {
		c.Rings = want
		imgs = append(imgs, c.Render(nil, 1, 2, rand.New(rand.NewPCG(1, 2))))
		homs = append(homs, c.Board)
	}
	got, fit, _, err := FitRings(imgs, homs, StandardRings)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range got.radii() {
		if d := math.Abs(r-want.radii()[i]) * MMPerUnit; d > 0.3 {
			t.Errorf("wire %d at %.2f mm, want %.2f", i, r*MMPerUnit, want.radii()[i]*MMPerUnit)
		}
	}
	for i, h := range fit {
		for _, p := range []Point{{0, 0}, {0.6, 0}, {0, -0.95}, {-0.7, 0.7}} {
			if d := dist(h.Apply(p), rig[i].Board.Apply(p)); d > 0.5 {
				t.Errorf("camera %d puts %v %.2f px off", i, p, d)
			}
		}
	}
}
