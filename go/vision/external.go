package vision

import (
	"image"
	"log/slog"

	"github.com/W3D3/dartcade-vision/go/detect"
)

// UseExternal makes d locate darts with the dartcade-vision binary at bin, started on the first
// dart (its frames give the cameras' sizes). The tracker and everything per shot stay in Go. The
// returned function stops the process.
func (d *Detector) UseExternal(bin string) func() {
	var ext *detect.Detector
	d.Locator = func(before, after, empty []*image.Gray) (Point, []Sighting, bool) {
		if ext == nil {
			cams := make([]detect.Camera, len(d.toImage))
			for i, h := range d.toImage {
				b := after[i].Bounds()
				cams[i] = detect.Camera{Homography: [9]float64(h), Width: b.Dx(), Height: b.Dy()}
			}
			var err error
			if ext, err = detect.Start(bin, cams, detect.Rings(d.Rings)); err != nil {
				slog.Error("rust detector", "err", err)
				ext = nil
				return Point{}, nil, false
			}
		}
		r, err := ext.Locate(empty, before, after)
		if err != nil {
			slog.Error("rust detector", "err", err)
			return Point{}, nil, false
		}
		var seen []Sighting
		for i, c := range r.Cameras {
			if c.Saw != "dart" || c.Tip == nil {
				continue
			}
			s := Sighting{Cam: i, Tip: Point{c.Tip.X, c.Tip.Y}, Area: c.AddedPx}
			if c.TipPixel != nil {
				s.Pixel = Point{c.TipPixel.X, c.TipPixel.Y}
			}
			seen = append(seen, s)
		}
		slog.Info("rust detector", "result", r.Result, "segment", r.Segment.Name, "agreement", r.Agreement)
		return Point{r.Tip.X, r.Tip.Y}, seen, r.Result == "dart"
	}
	return func() {
		if ext != nil {
			ext.Close()
		}
	}
}
