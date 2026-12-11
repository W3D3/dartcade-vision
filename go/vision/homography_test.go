package vision

import (
	"math"
	"math/rand/v2"
	"testing"
)

// A camera low and to the side of the board: a strong perspective, as the real rigs have.
var sideCam = Homography{180, 40, 640, -30, 90, 360, 0.05, -0.25, 1}

func TestFitRecoversAKnownHomography(t *testing.T) {
	src := CalibrationPoints()[:4]
	dst := make([]Point, 4)
	for i, p := range src {
		dst[i] = sideCam.Apply(p)
	}
	h, err := FitHomography(src, dst)
	if err != nil {
		t.Fatal(err)
	}
	// Four exact points fix it: every other board point lands where the true camera puts it
	for _, p := range []Point{{0, 0}, {0.3, -0.7}, {-0.9, 0.2}, {0, 0.6}} {
		got, want := h.Apply(p), sideCam.Apply(p)
		if d := math.Hypot(got.X-want.X, got.Y-want.Y); d > 1e-6 {
			t.Errorf("%v: %v, want %v", p, got, want)
		}
	}
	inv, err := h.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	if back := inv.Apply(h.Apply(Point{0.4, 0.1})); math.Hypot(back.X-0.4, back.Y-0.1) > 1e-9 {
		t.Errorf("round trip: %v", back)
	}
}

func TestFitAveragesClickNoise(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	var src, dst []Point
	for i := 0; i < 20; i++ { // twenty points round the double wire, clicked to within ~1 px
		a := float64(i) * math.Pi / 10
		p := Point{math.Cos(a), math.Sin(a)}
		q := sideCam.Apply(p)
		src, dst = append(src, p), append(dst, Point{q.X + rng.NormFloat64(), q.Y + rng.NormFloat64()})
	}
	h, err := FitHomography(src, dst)
	if err != nil {
		t.Fatal(err)
	}
	if e := ReprojectionError(h, src, dst); e > 1.5 {
		t.Errorf("reprojection error %.2f px", e)
	}
	// Mapped back, a pixel near the treble is within a millimetre or two of where it was
	inv, _ := h.Inverse()
	p := Point{0, 0.6}
	if got := inv.Apply(sideCam.Apply(p)); math.Hypot(got.X-p.X, got.Y-p.Y)*170 > 2 {
		t.Errorf("T20 maps back to %v", got)
	}
}

func TestFitRefusesDegeneratePoints(t *testing.T) {
	line := []Point{{0, 0}, {1, 0}, {2, 0}, {3, 0}}
	if _, err := FitHomography(line, line); err == nil {
		t.Error("collinear points gave a homography")
	}
	if _, err := FitHomography(line[:3], line[:3]); err == nil {
		t.Error("three points gave a homography")
	}
}
