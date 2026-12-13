package detect

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// binary is the dartcade-vision binary at DARTCADE_VISION_BIN: in go/,
// DARTCADE_VISION_BIN=$PWD/../target/release/dartcade-vision go test ./detect. Without it the test is
// skipped, except in CI, which builds the binary first.
func binary(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("DARTCADE_VISION_BIN")
	if bin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("DARTCADE_VISION_BIN not set")
		}
		t.Skip("DARTCADE_VISION_BIN not set")
	}
	return bin
}

func start(t *testing.T) *Detector {
	bin := binary(t)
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
	bin := binary(t)
	if _, err := Start(bin, []Camera{{[9]float64{}, 640, 480}}, Rings{}); err == nil || !strings.Contains(err.Error(), "singular") {
		t.Fatalf("err = %v", err)
	}
}

// board renders the empty regulation board through h (board → image) as dartcade-vision's own
// synthetic camera does: flat beds and bright wires.
func board(h [9]float64, w, ht int) *image.Gray {
	a, b, c, d, e, f, g, k, l := h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7], h[8]
	inv := [9]float64{e*l - f*k, c*k - b*l, b*f - c*e, f*g - d*l, a*l - c*g, c*d - a*f, d*k - e*g, b*g - a*k, a*e - b*d}
	img := image.NewGray(image.Rect(0, 0, w, ht))
	radii := []float64{0.037, 0.094, 0.582, 0.629, 0.953, 1}
	for y := range ht {
		for x := range w {
			px, py := float64(x)+0.5, float64(y)+0.5
			wq := inv[6]*px + inv[7]*py + inv[8]
			bx, by := (inv[0]*px+inv[1]*py+inv[2])/wq, (inv[3]*px+inv[4]*py+inv[5])/wq
			r := math.Hypot(bx, by)
			cw := math.Mod(math.Pi/2-math.Atan2(by, bx)+2*math.Pi+math.Pi/20, 2*math.Pi)
			m, even := math.Mod(cw, math.Pi/10), int(cw/(math.Pi/10))%2 == 0
			ring := r > 0.582 && r <= 0.629 || r > 0.953
			v := map[[2]bool]uint8{{true, true}: 80, {true, false}: 120, {false, true}: 35, {false, false}: 205}[[2]bool{ring, even}]
			switch {
			case slices.ContainsFunc(radii, func(w float64) bool { return math.Abs(r-w) < 0.004 }):
				v = 190
			case r > 1.35:
				v = 95
			case r > 1:
				v = 25
			case r <= 0.037:
				v = 110
			case r <= 0.094:
				v = 140
			case m < 0.004/r || math.Pi/10-m < 0.004/r:
				v = 190
			}
			img.Pix[y*img.Stride+x] = v
		}
	}
	return img
}

func apply(h [9]float64, x, y float64) Point {
	w := h[6]*x + h[7]*y + h[8]
	return Point{(h[0]*x + h[1]*y + h[2]) / w, (h[3]*x + h[4]*y + h[5]) / w}
}

// Two cameras looking up at the board from below, the second turned a third of the way round.
func views() ([][9]float64, []*image.Gray) {
	var homs [][9]float64
	var imgs []*image.Gray
	for _, turn := range []float64{0, 2 * math.Pi / 3} {
		c, s, px := math.Cos(turn), math.Sin(turn), 0.42*480
		h := [9]float64{px * c, -px * s, 320, -0.75 * px * s, -0.75 * px * c, 240, 0.2 * s, 0.2 * c, 1}
		homs, imgs = append(homs, h), append(imgs, board(h, 640, 480))
	}
	return homs, imgs
}

func TestCalibrateFindsTheBoardFromAClickOnThe20(t *testing.T) {
	bin := binary(t)
	homs, imgs := views()
	regulation := Rings{0.037, 0.094, 0.582, 0.629, 0.953}
	var cams []CalibrateCamera
	for i, h := range homs {
		twenty := apply(h, 0.02, 0.8)
		cams = append(cams, CalibrateCamera{Frame: imgs[i], Twenty: &twenty})
	}
	blank := image.NewGray(image.Rect(0, 0, 640, 480))
	cams = append(cams, CalibrateCamera{Frame: blank, Twenty: &Point{320, 100}})
	fits, _, err := Calibrate(bin, cams, regulation, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, h := range homs {
		if fits[i].Error != "" {
			t.Fatalf("camera %d: %s", i, fits[i].Error)
		}
		for _, p := range []Point{{0, 0}, {0.6, 0}, {0, -0.95}, {-0.7, 0.7}} {
			got, want := apply(fits[i].Homography, p.X, p.Y), apply(h, p.X, p.Y)
			if d := math.Hypot(got.X-want.X, got.Y-want.Y); d > 1 {
				t.Errorf("camera %d puts %v %.2f px off", i, p, d)
			}
		}
	}
	if fits[2].Error == "" {
		t.Error("calibrated a blank frame")
	}
	// The rings measured from both cameras: the regulation ones they were drawn with
	_, rings, err := Calibrate(bin, cams[:2], regulation, true)
	if err != nil {
		t.Fatal(err)
	}
	for i, got := range []float64{rings.Bull25, rings.Single, rings.Treble, rings.Outer} {
		if want := []float64{0.094, 0.582, 0.629, 0.953}[i]; math.Abs(got-want)*170 > 0.3 {
			t.Errorf("ring %d at %.1f mm, want %.1f", i, got*170, want*170)
		}
	}
	if _, _, err := Calibrate(bin, cams, regulation, true); err == nil || !strings.Contains(err.Error(), "camera 2") {
		t.Errorf("fitting rings with an uncalibrated camera: err = %v", err)
	}
}

// Each camera found again from its own earlier calibration, no click; one whose board looks turned
// by a whole segment since is refused, not given the wrong 20.
func TestCalibrateFindsTheBoardAgainFromThePreviousCalibration(t *testing.T) {
	bin := binary(t)
	homs, imgs := views()
	var cams []CalibrateCamera
	for i := range homs {
		cams = append(cams, CalibrateCamera{Frame: imgs[i], Previous: &homs[i]})
	}
	// camera 0's calibration turned by a segment: its 20 now on the 1
	c, s := math.Cos(-math.Pi/10), math.Sin(-math.Pi/10)
	h := homs[0]
	turned := [9]float64{h[0]*c + h[1]*s, -h[0]*s + h[1]*c, h[2], h[3]*c + h[4]*s, -h[3]*s + h[4]*c, h[5], h[6]*c + h[7]*s, -h[6]*s + h[7]*c, h[8]}
	cams = append(cams, CalibrateCamera{Frame: imgs[0], Previous: &turned})
	fits, _, err := Calibrate(bin, cams, Rings{0.037, 0.094, 0.582, 0.629, 0.953}, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, h := range homs {
		if fits[i].Error != "" {
			t.Fatalf("camera %d: %s", i, fits[i].Error)
		}
		for _, p := range []Point{{0, 0}, {0.6, 0}, {0, -0.95}, {-0.7, 0.7}} {
			got, want := apply(fits[i].Homography, p.X, p.Y), apply(h, p.X, p.Y)
			if d := math.Hypot(got.X-want.X, got.Y-want.Y); d > 1 {
				t.Errorf("camera %d puts %v %.2f px off", i, p, d)
			}
		}
	}
	if fits[2].Error == "" {
		t.Error("calibrated from a calibration turned by a segment")
	}
}

func TestCalibrateSaysWhatTheBinaryPrinted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binary is a shell script")
	}
	bin := filepath.Join(t.TempDir(), "dartcade-vision")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat > /dev/null\necho 'out of memory' >&2\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	frame := image.NewGray(image.Rect(0, 0, 4, 4))
	if _, _, err := Calibrate(bin, []CalibrateCamera{{Frame: frame, Twenty: &Point{1, 1}}}, Rings{}, false); err == nil || !strings.HasSuffix(err.Error(), ": out of memory") {
		t.Fatalf("err = %v", err)
	}
}
