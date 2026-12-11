package vision

import (
	"image"
	"math/rand/v2"
	"path/filepath"
	"testing"
)

// The frame rate doesn't change the pixels a homography maps, so only the frame size decides
// whether a saved calibration still fits.
func TestCalibrationFitsByFrameSizeOnly(t *testing.T) {
	at15 := Size{1280, 720, 15}
	cams := []*Camera{newCamera(Device{Input: "a"}, Size{1280, 720, 10}), newCamera(Device{Input: "b"}, Size{1280, 720, 10})}
	cal := Calibration{}.With(CameraCalibration{Device: "a"}, at15).With(CameraCalibration{Device: "b"}, at15)

	path := filepath.Join(t.TempDir(), "vision.json")
	if err := cal.Save(path); err != nil {
		t.Fatal(err)
	}
	cal, err := LoadCalibration(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cams {
		if _, ok := cal.For(c); !ok {
			t.Errorf("camera %s lost its calibration at another frame rate", c.Device.Input)
		}
	}
	// Recalibrating one camera at the new rate keeps the other's
	cal = cal.With(CameraCalibration{Device: "a", ErrorPx: 1}, cams[0].Size)
	if b, ok := cal.For(cams[1]); !ok || b.Device != "b" {
		t.Error("recalibrating camera a erased camera b")
	}
	// Another frame size: nothing fits, and the new calibration starts afresh
	big := newCamera(Device{Input: "b"}, Size{1920, 1080, 10})
	if _, ok := cal.For(big); ok {
		t.Error("a 720p calibration fits a 1080p camera")
	}
	if cal = cal.With(CameraCalibration{Device: "a"}, big.Size); len(cal.Cameras) != 1 {
		t.Errorf("kept %d calibrations from another frame size", len(cal.Cameras))
	}
}

// A straightened frame shows the board as the board units have it: the bull in the middle, the 20
// straight up, r = 1 a third of the width out.
func TestStraightenPutsTheBoardUpright(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	cam := SynthRig(1280, 720)[0]
	plain := Straighten(cam.Render(nil, 1, 0, rng), cam.Board, 600)
	dart := Straighten(cam.Render([]SynthDart{{Tip: Point{0, 0.6}}}, 1, 0, rng), cam.Board, 600)
	if plain.Rect.Dx() != 600 || plain.Rect.Dy() != 600 {
		t.Fatalf("size %v", plain.Rect)
	}
	// The tip at (0, 0.6) lands 0.6 × 200 px above the centre
	tip := image.Point{300, 300 - 120}
	if d := int(plain.GrayAt(tip.X, tip.Y).Y) - int(dart.GrayAt(tip.X, tip.Y).Y); d > -20 && d < 20 {
		t.Errorf("no dart at %v: %d before, %d after", tip, plain.GrayAt(tip.X, tip.Y).Y, dart.GrayAt(tip.X, tip.Y).Y)
	}
}
