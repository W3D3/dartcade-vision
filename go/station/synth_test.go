package station

import (
	"image"
	"math"
	"math/rand/v2"
	"os"
	"testing"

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

// detectorBin is the dartcade-vision binary at DARTCADE_VISION_BIN. Without it the test is skipped,
// except in CI, which builds the binary first.
func detectorBin(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("DARTCADE_VISION_BIN")
	if bin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("DARTCADE_VISION_BIN not set")
		}
		t.Skip("DARTCADE_VISION_BIN not set: the dartcade-vision binary locates the darts")
	}
	return bin
}
