package vision

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
)

// MMPerUnit is a board unit in millimetres: the outer double wire of a regulation board is 170 mm
// from the centre.
const MMPerUnit = 170.0

// CameraCalibration is one camera's: the pixels clicked for CalibrationPoints and the homography
// fitted to them, or (Edges > 0) the click on the 20 and the homography AutoCalibrate fitted to the
// board's edges.
type CameraCalibration struct {
	Device  string     `json:"device"` // Device.Input, so a camera moved to another port is noticed
	Clicks  []Point    `json:"clicks"`
	Board   Homography `json:"homography"` // board → image
	ErrorPx float64    `json:"errorPx"`
	ErrorMM float64    `json:"errorMm"`
	Edges   int        `json:"edges,omitempty"`
}

// Calibration is every camera's, in the bridge's state dir as vision.json, for frames of
// Width×Height pixels (the frame rate doesn't matter: a homography maps pixels).
type Calibration struct {
	Width   int                 `json:"width"`
	Height  int                 `json:"height"`
	Cameras []CameraCalibration `json:"cameras"`
	Rings   *Rings              `json:"rings,omitempty"` // the board's, measured by FitRings; nil: the regulation sizes
}

// Board is the board's rings: measured, else the regulation sizes.
func (c Calibration) Board() Rings {
	if c.Rings != nil {
		return *c.Rings
	}
	return StandardRings
}

func (c Calibration) fits(s Size) bool { return c.Width == s.Width && c.Height == s.Height }

// Calibrate fits a camera's homography to its clicks on CalibrationPoints.
func Calibrate(device string, clicks []Point) (CameraCalibration, error) {
	targets := CalibrationPoints()
	if len(clicks) != len(targets) {
		return CameraCalibration{}, fmt.Errorf("vision: %d clicks, want %d", len(clicks), len(targets))
	}
	h, err := FitHomography(targets, clicks)
	if err != nil {
		return CameraCalibration{}, err
	}
	inv, err := h.Inverse()
	if err != nil {
		return CameraCalibration{}, err
	}
	var mm float64
	for i, c := range clicks {
		p := inv.Apply(c)
		mm += (p.X-targets[i].X)*(p.X-targets[i].X) + (p.Y-targets[i].Y)*(p.Y-targets[i].Y)
	}
	return CameraCalibration{
		Device: device, Clicks: clicks, Board: h,
		ErrorPx: ReprojectionError(h, targets, clicks),
		ErrorMM: math.Sqrt(mm/float64(len(clicks))) * MMPerUnit,
	}, nil
}

// AutoCalibration is a camera's calibration found by AutoCalibrate in img (the empty board) from a
// click on the 20's bed. Its error in millimetres is the edges' at the board's scale round the bull.
func AutoCalibration(device string, img *image.Gray, twenty Point, rings Rings) (CameraCalibration, RefineStats, error) {
	h, stats, err := AutoCalibrate(img, twenty, rings)
	if err != nil {
		return CameraCalibration{}, stats, err
	}
	return CameraCalibration{
		Device: device, Clicks: []Point{twenty}, Board: h,
		ErrorPx: stats.ErrorPx, ErrorMM: stats.ErrorPx / pxPerMM(h), Edges: stats.Points,
	}, stats, nil
}

// pxPerMM is how many pixels a millimetre on the board is round the bull, as h shows it.
func pxPerMM(h Homography) float64 {
	o, x, y := h.Apply(Point{}), h.Apply(Point{0.1, 0}), h.Apply(Point{0, 0.1})
	return (math.Hypot(x.X-o.X, x.Y-o.Y) + math.Hypot(y.X-o.X, y.Y-o.Y)) / 2 / (0.1 * MMPerUnit)
}

// LoadCalibration reads path; a missing file is an empty calibration.
func LoadCalibration(path string) (Calibration, error) {
	var c Calibration
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

// Save writes the calibration to path atomically.
func (c Calibration) Save(path string) error {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".vision-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// For is the calibration of cam, if it has one for cam's frame size.
func (c Calibration) For(cam *Camera) (CameraCalibration, bool) {
	if !c.fits(cam.Size) {
		return CameraCalibration{}, false
	}
	for _, cc := range c.Cameras {
		if cc.Device == cam.Device.Input {
			return cc, true
		}
	}
	return CameraCalibration{}, false
}

// With is c with cam's calibration, made at frame size s, replaced or added. Calibrations made at
// another frame size no longer fit and are dropped.
func (c Calibration) With(cam CameraCalibration, s Size) Calibration {
	out := Calibration{Width: s.Width, Height: s.Height, Rings: c.Rings} // the board is the same at any frame size
	if !c.fits(s) {
		out.Cameras = []CameraCalibration{cam}
		return out
	}
	for _, cc := range c.Cameras {
		if cc.Device != cam.Device {
			out.Cameras = append(out.Cameras, cc)
		}
	}
	out.Cameras = append(out.Cameras, cam)
	return out
}
