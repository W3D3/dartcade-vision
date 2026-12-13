// Package detect is the Go client for dartcade-vision, used by the station and, later, by dartcade's
// bridge. It runs dartcade-vision as a child process: the caller keeps its frames and motion
// tracking (vision.Tracker) and hands over the three boards of each dart. It is plain Go (no cgo),
// so the bridge keeps building with CGO_ENABLED=0; only dartcade-vision contains OpenCV.
package detect

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os/exec"
	"sync"
)

// version is the protocol version spoken (see src/bin/dartcade-vision.rs).
const version = 1

// Camera is one camera's calibration: board → image (row-major, pixel centres at +0.5, as
// vision.Homography) and its frame size.
type Camera struct {
	Homography [9]float64 `json:"homography"`
	Width      int        `json:"width"`
	Height     int        `json:"height"`
}

// Rings are the board's wire radii in board units, with vision.Rings' JSON names.
type Rings struct {
	Bull50 float64 `json:"bull50"`
	Bull25 float64 `json:"bull25"`
	Single float64 `json:"single"`
	Treble float64 `json:"treble"`
	Outer  float64 `json:"outer"`
}

// Point is in board units (y up, the outer double wire at r = 1), or in image pixels.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Segment is a scored segment, as the backend's Segment (backend/src/shared/board.ts).
type Segment struct {
	Name       string `json:"name"` // Bull, 25, S20, T20, D20, M20 (a miss next to the 20)
	Number     int    `json:"number"`
	Bed        string `json:"bed"` // Outside, Single, SingleInner, SingleOuter, Triple, Double
	Multiplier int    `json:"multiplier"`
}

// Sighting is one camera's read of the change.
type Sighting struct {
	Saw       string `json:"saw"` // dart (landed), change (a dart knocked or pulled), nothing
	Tip       *Point `json:"tip"`
	TipPixel  *Point `json:"tip_px"`
	AddedPx   int    `json:"added_px"`
	RemovedPx int    `json:"removed_px"`
}

// Result is the answer for one dart. Result is "dart" (Tip, Segment and Agreement set), "bounce"
// (the board changed but no camera saw a dart land) or "none".
type Result struct {
	Result    string     `json:"result"`
	Tip       Point      `json:"tip"`
	Segment   Segment    `json:"segment"`
	Agreement string     `json:"agreement"` // all, some or one: how many cameras' lines meet in the segment
	Cameras   []Sighting `json:"cameras"`
	Error     string     `json:"error"`
}

// ErrRefused is in the error of a request dartcade-vision answered with an error: it read the whole
// request and is ready for the next one. Any other error from Locate may leave it dead or out of step.
var ErrRefused = errors.New("refused")

// Detector is a running dartcade-vision. Locate may be called from several goroutines; calls queue.
type Detector struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	cams []Camera
}

// Start runs bin with the board's calibration.
func Start(bin string, cams []Camera, rings Rings) (*Detector, error) {
	cfg, err := json.Marshal(struct {
		V       int      `json:"v"`
		Cameras []Camera `json:"cameras"`
		Rings   Rings    `json:"rings"`
	}{version, cams, rings})
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	d := &Detector{cmd: cmd, in: in, out: bufio.NewReader(out), cams: cams}
	if _, err := in.Write(append(cfg, '\n')); err != nil {
		d.Close()
		return nil, err
	}
	if _, err := d.read(); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// Locate finds the dart that landed between before and after. empty is the board at the visit's
// start (nil: not known, before stands in). One image per camera, in Start's order and sizes.
func (d *Detector) Locate(empty, before, after []*image.Gray) (Result, error) {
	if empty == nil {
		empty = before
	}
	boards := [][]*image.Gray{empty, before, after}
	for _, frames := range boards { // all checked before any is sent: a half-sent request desyncs the stream
		if len(frames) != len(d.cams) {
			return Result{}, fmt.Errorf("detect: %d frames for %d cameras", len(frames), len(d.cams))
		}
		for i, img := range frames {
			if b := img.Bounds(); b.Dx() != d.cams[i].Width || b.Dy() != d.cams[i].Height {
				return Result{}, fmt.Errorf("detect: camera %d frame %dx%d, calibrated %dx%d", i, b.Dx(), b.Dy(), d.cams[i].Width, d.cams[i].Height)
			}
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, frames := range boards {
		for _, img := range frames {
			if err := writeGray(d.in, img); err != nil {
				return Result{}, err
			}
		}
	}
	return d.read()
}

func (d *Detector) read() (Result, error) {
	line, err := d.out.ReadBytes('\n')
	if err != nil {
		return Result{}, fmt.Errorf("detect: %w", err)
	}
	var r Result
	if err := json.Unmarshal(line, &r); err != nil {
		return Result{}, fmt.Errorf("detect: %w", err)
	}
	if r.Error != "" {
		return r, fmt.Errorf("detect: %w: %s", ErrRefused, r.Error)
	}
	return r, nil
}

func writeGray(w io.Writer, img *image.Gray) error {
	b := img.Bounds()
	if img.Stride == b.Dx() && b.Min == (image.Point{}) {
		_, err := w.Write(img.Pix[:b.Dx()*b.Dy()])
		return err
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		o := img.PixOffset(b.Min.X, y)
		if _, err := w.Write(img.Pix[o : o+b.Dx()]); err != nil {
			return err
		}
	}
	return nil
}

// CalibrateCamera is one camera's part of a calibration: its frame of the empty board, and one of
// Twenty (a click on the 20's bed, from which the board is found), Clicks (on the five points
// dartcade-vision's calibrate::click_points names), Previous (an earlier calibration of the
// camera, which may have moved since: the board is found with the 20 where that had it) or
// Homography (a calibration within a few pixels, fitted to the board's edges).
type CalibrateCamera struct {
	Frame      *image.Gray `json:"-"`
	Twenty     *Point      `json:"twenty,omitempty"`
	Clicks     []Point     `json:"clicks,omitempty"`
	Previous   *[9]float64 `json:"previous,omitempty"`
	Homography *[9]float64 `json:"homography,omitempty"`
}

// Fit is one camera's calibration (board → image) and how well it fits: the board edges it rests
// on (0 for clicks), and their distance from it, root mean square. Error says why a camera
// couldn't be calibrated, for a person to read.
type Fit struct {
	Homography [9]float64 `json:"homography"`
	Points     int        `json:"points"`
	ErrorPx    float64    `json:"error_px"`
	ErrorMM    float64    `json:"error_mm"`
	Error      string     `json:"error"`
}

// Calibrate runs bin once to calibrate cams, each with the board's rings. With fitRings it also
// measures the rings from every camera and fits each to them (every camera must calibrate), and
// returns the rings measured; otherwise the rings given.
func Calibrate(bin string, cams []CalibrateCamera, rings Rings, fitRings bool) ([]Fit, Rings, error) {
	type camera struct {
		CalibrateCamera
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	req := struct {
		V        int      `json:"v"`
		Cameras  []camera `json:"cameras"`
		Rings    Rings    `json:"rings"`
		FitRings bool     `json:"fit_rings"`
	}{V: version, Rings: rings, FitRings: fitRings}
	for _, c := range cams {
		b := c.Frame.Bounds()
		req.Cameras = append(req.Cameras, camera{c, b.Dx(), b.Dy()})
	}
	line, err := json.Marshal(req)
	if err != nil {
		return nil, rings, err
	}
	cmd := exec.Command(bin, "calibrate")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, rings, err
	}
	go func() {
		defer in.Close()
		if _, err := in.Write(append(line, '\n')); err != nil {
			return
		}
		for _, c := range cams {
			if writeGray(in, c.Frame) != nil {
				return
			}
		}
	}()
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(bytes.TrimSpace(exit.Stderr)) > 0 {
		return nil, rings, fmt.Errorf("calibrate: %w: %s", err, bytes.TrimSpace(exit.Stderr))
	}
	if err != nil {
		return nil, rings, fmt.Errorf("calibrate: %w", err)
	}
	var res struct {
		Cameras []Fit  `json:"cameras"`
		Rings   Rings  `json:"rings"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, rings, fmt.Errorf("calibrate: %w", err)
	}
	if res.Error != "" {
		return nil, rings, errors.New("calibrate: " + res.Error)
	}
	return res.Cameras, res.Rings, nil
}

// Close ends the process.
func (d *Detector) Close() error {
	d.in.Close()
	return d.cmd.Wait()
}
