package vision

import (
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // the cameras send MJPEG, so recordings are JPEG
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Shot is one moment seen by every camera: View[i] is camera i's grayscale frame.
type Shot struct {
	At   time.Time
	View []*image.Gray
}

// Shots gives shots in time order; Next returns io.EOF after the last.
// Implementations: Replay (a recorded directory); live V4L2 capture comes in a later PR.
type Shots interface {
	Next() (Shot, error)
}

// Replay reads a directory of frames named <shot>-<camera>.png or .jpg (0001-0.jpg, 0001-1.jpg, …),
// a shot every Interval from Start. Every shot must have the same cameras.
type Replay struct {
	files    [][]string // [shot][camera]
	next     int
	Start    time.Time
	Interval time.Duration
}

var frameName = regexp.MustCompile(`^(\d+)-(\d+)\.(png|jpe?g)$`)

// OpenReplay lists dir's frames.
func OpenReplay(dir string) (*Replay, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	byShot := map[int]map[int]string{}
	for _, e := range entries {
		m := frameName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		shot, _ := strconv.Atoi(m[1])
		cam, _ := strconv.Atoi(m[2])
		if byShot[shot] == nil {
			byShot[shot] = map[int]string{}
		}
		byShot[shot][cam] = filepath.Join(dir, e.Name())
	}
	keys := make([]int, 0, len(byShot))
	for k := range byShot {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	r := &Replay{Start: time.Unix(0, 0), Interval: time.Second / 30}
	for _, k := range keys {
		cams := byShot[k]
		files := make([]string, len(cams))
		for c := range files {
			if cams[c] == "" {
				return nil, fmt.Errorf("vision: shot %d has no frame from camera %d", k, c)
			}
			files[c] = cams[c]
		}
		if len(r.files) > 0 && len(files) != len(r.files[0]) {
			return nil, fmt.Errorf("vision: shot %d has %d cameras, shot %d had %d", k, len(files), keys[0], len(r.files[0]))
		}
		r.files = append(r.files, files)
	}
	return r, nil
}

func (r *Replay) Next() (Shot, error) {
	if r.next >= len(r.files) {
		return Shot{}, io.EOF
	}
	s := Shot{At: r.Start.Add(time.Duration(r.next) * r.Interval)}
	for _, path := range r.files[r.next] {
		g, err := ReadGray(path)
		if err != nil {
			return Shot{}, err
		}
		s.View = append(s.View, g)
	}
	r.next++
	return s, nil
}

func ReadGray(path string) (*image.Gray, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("vision: %s: %w", path, err)
	}
	// The detector reads Pix as tightly packed rows from (0, 0): a decoder's padded or offset image
	// (Go's JPEG decoder pads to 8-pixel blocks) is copied into one that is.
	if g, ok := img.(*image.Gray); ok && g.Rect.Min == (image.Point{}) && g.Stride == g.Rect.Dx() {
		return g, nil
	}
	g := image.NewGray(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(g, g.Bounds(), img, img.Bounds().Min, draw.Src)
	return g, nil
}
