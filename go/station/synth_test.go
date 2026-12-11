package station

import (
	"image"
	"math"
	"math/rand/v2"

	"github.com/W3D3/dartcade-vision/go/vision"
)

func render(rig []*vision.SynthCamera, darts []vision.SynthDart, rng *rand.Rand) []*image.Gray {
	views := make([]*image.Gray, len(rig))
	for i, c := range rig {
		views[i] = c.Render(darts, 1, 2, rng)
	}
	return views
}

func calibrations(rig []*vision.SynthCamera) []vision.Homography {
	hs := make([]vision.Homography, len(rig))
	for i, c := range rig {
		hs[i] = c.Board
	}
	return hs
}

// errorAgainst is how far h puts board points from where truth does, at worst, in pixels.
func errorAgainst(h vision.Homography, truth func(vision.Point) vision.Point) float64 {
	var worst float64
	for r := 0.1; r <= 1; r += 0.1 {
		for a := 0.0; a < 2*math.Pi; a += math.Pi / 12 {
			p := vision.Point{X: r * math.Cos(a), Y: r * math.Sin(a)}
			q, want := h.Apply(p), truth(p)
			worst = math.Max(worst, math.Hypot(q.X-want.X, q.Y-want.Y))
		}
	}
	return worst
}
