package detect

import (
	"image"
	"os"
	"strings"
	"testing"
)

// Needs the binary: DARTCADE_VISION_BIN=../../target/release/dartcade-vision go test (inside nix develop).
func start(t *testing.T) *Detector {
	bin := os.Getenv("DARTCADE_VISION_BIN")
	if bin == "" {
		t.Skip("DARTCADE_VISION_BIN not set")
	}
	// A board seen square-on, 400 px across, in a 640×480 frame (y flips: board y is up).
	h := [9]float64{200, 0, 320, 0, -200, 240, 0, 0, 1}
	cams := []Camera{{h, 640, 480}, {h, 640, 480}}
	d, err := Start(bin, cams, Rings{0.037, 0.094, 0.582, 0.629, 0.953})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func frames(n int) []*image.Gray {
	var fs []*image.Gray
	for range n {
		fs = append(fs, image.NewGray(image.Rect(0, 0, 640, 480)))
	}
	return fs
}

func TestUnchangedBoardIsNothing(t *testing.T) {
	d := start(t)
	for range 2 { // the process answers request after request
		r, err := d.Locate(nil, frames(2), frames(2))
		if err != nil {
			t.Fatal(err)
		}
		if r.Result != "none" || len(r.Cameras) != 2 {
			t.Fatalf("got %+v, want none from 2 cameras", r)
		}
	}
}

func TestSubImageFramesAreSentRowByRow(t *testing.T) {
	d := start(t)
	big := image.NewGray(image.Rect(0, 0, 700, 500))
	sub := big.SubImage(image.Rect(10, 10, 650, 490)).(*image.Gray)
	if r, err := d.Locate(nil, []*image.Gray{sub, sub}, frames(2)); err != nil || r.Result != "none" {
		t.Fatalf("got %+v, %v", r, err)
	}
}

func TestWrongFrameSizeIsRefusedBeforeSending(t *testing.T) {
	d := start(t)
	// camera 0 fits, camera 1 doesn't: nothing may reach the process
	mixed := []*image.Gray{frames(1)[0], image.NewGray(image.Rect(0, 0, 320, 240))}
	if _, err := d.Locate(nil, mixed, frames(2)); err == nil || !strings.Contains(err.Error(), "camera 1 frame 320x240") {
		t.Fatalf("err = %v", err)
	}
	if r, err := d.Locate(nil, frames(2), frames(2)); err != nil || r.Result != "none" {
		t.Fatalf("after a refused call: %+v, %v", r, err)
	}
}

func TestBadCalibrationIsAnError(t *testing.T) {
	bin := os.Getenv("DARTCADE_VISION_BIN")
	if bin == "" {
		t.Skip("DARTCADE_VISION_BIN not set")
	}
	if _, err := Start(bin, []Camera{{[9]float64{}, 640, 480}}, Rings{}); err == nil || !strings.Contains(err.Error(), "singular") {
		t.Fatalf("err = %v", err)
	}
}
