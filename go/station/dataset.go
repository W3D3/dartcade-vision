package station

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/W3D3/dartcade-vision/go/vision"
)

// A dataset is a directory of darts recorded straight from the board's cameras by
// `dartcade-vision-station --record`, labelled by a person (live on the station's page or later
// with `dartcade-vision-station label`):
//
//	dataset.json            provenance (DatasetInfo)
//	<id>/before-<cam>.png   each camera before the change, lossless gray
//	<id>/after-<cam>.png    and after it
//	<id>/clip-NN-<cam>.jpg  the shots in between, from just before the change began (JPEG)
//	<id>/record.json        Record: what the detector said and the label
//
// The frames are the cameras' whole view, the room around the board included: keep a dataset on
// the machine it was recorded on, and crop it to the board before sharing it.

const datasetFormat = 1

// DatasetInfo is dataset.json.
type DatasetInfo struct {
	Format  int       `json:"format"`
	Source  string    `json:"source"`
	Created time.Time `json:"created"`
}

// Record is one settled change of the board: a dart, or something the detector could not score.
type Record struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Index int       `json:"index"` // the dart's place in its visit, as the tracker counted
	// Homographies are each camera's calibration (board → image) when it was recorded, so a
	// recalibration later in the session doesn't move its labels.
	Homographies []vision.Homography `json:"homographies"`
	Rings        *vision.Rings       `json:"rings,omitempty"` // the board's when it was recorded; nil: the regulation sizes
	Detected     *Detection          `json:"detected"`        // nil: the detector found no dart
	Label        *Label              `json:"label,omitempty"`
	// ClipMs is when each shot of the clip (clip-NN-<cam>.jpg) was taken, in milliseconds after the
	// first: the shots from just before the change began until it settled.
	ClipMs []int64 `json:"clipMs,omitempty"`
	// OnsetMs is when each camera first saw the change, in ClipMs's time (-1: never): cameras
	// that disagree by much are running behind one another.
	OnsetMs []int64 `json:"onsetMs,omitempty"`
}

// Detection is what the detector made of it.
type Detection struct {
	Tip        vision.Point      `json:"tip"`
	Segment    string            `json:"segment"`
	Sightings  []vision.Sighting `json:"sightings"`
	SpreadMM   float64           `json:"spreadMm"`   // see Assess
	Confidence string            `json:"confidence"` // see Assess
}

// Label kinds.
const (
	LabelTip     = "tip"     // the tip was clicked, on the board view or on cameras
	LabelSegment = "segment" // only the segment is known (typed), not the spot
	LabelMiss    = "miss"    // a dart off the board: no tip to click
	LabelBounce  = "bounce"  // a dart that hit the board and fell out
	LabelNoDart  = "nodart"  // not a dart at all (a hand, a shadow, the light)
	LabelTakeout = "takeout" // darts being pulled out
)

// Label is what a person says happened. A tip is clicked either on the board view (Board, in board
// units) or on one or more cameras (Clicks, pixels per camera: the truth, whose board position
// through the record's homographies is averaged over the cameras clicked); the latest way wins.
// Tip is the board position either way.
type Label struct {
	Kind    string        `json:"kind"`
	Board   *vision.Point `json:"board,omitempty"`
	Clicks  []Click       `json:"clicks,omitempty"`
	Tip     *vision.Point `json:"tip,omitempty"`
	Segment string        `json:"segment,omitempty"`
}

// Click is the tip as clicked on one camera's after frame.
type Click struct {
	Cam   int          `json:"cam"`
	Pixel vision.Point `json:"pixel"`
}

// Dataset is the records of one directory, or in memory only (dir empty: nothing is written).
type Dataset struct {
	dir     string
	mu      sync.Mutex
	records []*Record
	recent  []recentFrames // the newest records' frames, for the board view before (or without) the files
	writes  sync.WaitGroup // frames being written
	queue   chan func()    // the writes, one at a time: a dart's images must not take every core from the cameras' ffmpeg
	Fail    func(error)    // hears a failed background write; optional
}

type recentFrames struct {
	id            string
	before, after []*image.Gray
}

// keepRecent is how many records' frames stay in memory (three 720p cameras: about 5.5 MB each).
const keepRecent = 10

// OpenDataset reads dir's records, creating the directory and its dataset.json if needed. An
// empty dir is a dataset kept in memory.
func OpenDataset(dir string) (*Dataset, error) {
	d := &Dataset{dir: dir}
	if dir == "" {
		return d, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	info := filepath.Join(dir, "dataset.json")
	if _, err := os.Stat(info); errors.Is(err, os.ErrNotExist) {
		raw, _ := json.MarshalIndent(DatasetInfo{
			Format:  datasetFormat,
			Source:  "Captured directly from the board's cameras by the dartcade-vision station",
			Created: time.Now().UTC(),
		}, "", "  ")
		if err := os.WriteFile(info, raw, 0o644); err != nil {
			return nil, err
		}
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*", "record.json"))
	slices.Sort(paths)
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var r Record
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("vision: %s: %w", p, err)
		}
		d.records = append(d.records, &r)
	}
	return d, nil
}

// Dir is where the dataset is kept; empty in memory.
func (d *Dataset) Dir() string { return d.dir }

// Add records a change: its frames are written in the background (they are never written to again,
// so no copy), its record.json last.
func (d *Dataset) Add(at time.Time, index int, homs []vision.Homography, rings vision.Rings, before, after []*image.Gray, det *Detection, clip []vision.Shot) *Record {
	d.mu.Lock()
	r := &Record{ID: fmt.Sprintf("%s-%04d", at.Format("20060102-150405"), len(d.records)+1), At: at, Index: index, Homographies: homs, Rings: &rings, Detected: det}
	for _, s := range clip {
		r.ClipMs = append(r.ClipMs, s.At.Sub(clip[0].At).Milliseconds())
	}
	d.records = append(d.records, r)
	d.recent = append(d.recent, recentFrames{r.ID, before, after})
	if len(d.recent) > keepRecent {
		d.recent = d.recent[1:]
	}
	if d.dir == "" {
		d.mu.Unlock()
		return r
	}
	if err := os.MkdirAll(filepath.Join(d.dir, r.ID), 0o755); err != nil {
		d.mu.Unlock()
		d.fail(err)
		return r
	}
	d.writes.Add(1)
	if d.queue == nil {
		d.queue = make(chan func(), 64)
		go func() {
			for write := range d.queue {
				write()
			}
		}()
	}
	queue := d.queue
	d.mu.Unlock() // each write takes mu when it saves record.json: queue it without holding it
	queue <- func() {
		defer d.writes.Done()
		for phase, views := range map[string][]*image.Gray{"before": before, "after": after} {
			for cam, v := range views {
				if err := writePNGFile(d.FramePath(r.ID, phase, cam), v); err != nil {
					d.fail(err)
				}
			}
		}
		for i, s := range clip {
			for cam, v := range s.View {
				if err := writeJPEGFile(filepath.Join(d.dir, r.ID, fmt.Sprintf("clip-%02d-%d.jpg", i, cam)), v); err != nil {
					d.fail(err)
				}
			}
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.save(r)
	}
	return r
}

// Frames is a record's before and after frames: from memory for the newest, else from its files.
func (d *Dataset) Frames(id string) (before, after []*image.Gray, err error) {
	d.mu.Lock()
	r, err := d.find(id)
	for _, f := range d.recent {
		if f.id == id {
			d.mu.Unlock()
			return f.before, f.after, nil
		}
	}
	d.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	if d.dir == "" {
		return nil, nil, fmt.Errorf("vision: the frames of %s are no longer kept", id)
	}
	for cam := range r.Homographies {
		b, errB := vision.ReadGray(d.FramePath(id, "before", cam))
		a, errA := vision.ReadGray(d.FramePath(id, "after", cam))
		if err := errors.Join(errB, errA); err != nil {
			return nil, nil, err
		}
		before, after = append(before, b), append(after, a)
	}
	return before, after, nil
}

func writeJPEGFile(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 85}); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// recentFrame is one of a record's frames while it is still kept in memory, else nil.
func (d *Dataset) recentFrame(id, phase string, cam int) *image.Gray {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, f := range d.recent {
		if f.id == id && cam >= 0 && cam < len(f.after) {
			if phase == "before" {
				return f.before[cam]
			}
			return f.after[cam]
		}
	}
	return nil
}

// Wait waits for the frames being written: call it before exiting, after the last Add.
func (d *Dataset) Wait() { d.writes.Wait() }

// FramePath is a record's frame file.
func (d *Dataset) FramePath(id, phase string, cam int) string {
	return filepath.Join(d.dir, id, fmt.Sprintf("%s-%d.png", phase, cam))
}

// Records is a copy of every record, oldest first.
func (d *Dataset) Records() []Record {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]Record, len(d.records))
	for i, r := range d.records {
		out[i] = *r
	}
	return out
}

// Click sets the tip as clicked on cam (replacing that camera's earlier click) and returns the
// record as it now is.
func (d *Dataset) Click(id string, cam int, px vision.Point) (Record, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r, err := d.find(id)
	if err != nil {
		return Record{}, err
	}
	if cam < 0 || cam >= len(r.Homographies) {
		return Record{}, fmt.Errorf("vision: no camera %d", cam)
	}
	l := Label{Kind: LabelTip}
	if r.Label != nil && r.Label.Kind == LabelTip && r.Label.Board == nil {
		l.Clicks = slices.DeleteFunc(slices.Clone(r.Label.Clicks), func(c Click) bool { return c.Cam == cam })
	}
	l.Clicks = append(l.Clicks, Click{Cam: cam, Pixel: px})
	tip, err := tipOfClicks(l.Clicks, r.Homographies)
	if err != nil {
		return Record{}, err
	}
	l.Tip, l.Segment = &tip, r.Board().SegmentAt(tip).Name
	r.Label = &l
	d.save(r)
	return *r, nil
}

// ClickBoard sets the tip as clicked on the board view, replacing any camera clicks.
func (d *Dataset) ClickBoard(id string, p vision.Point) (Record, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r, err := d.find(id)
	if err != nil {
		return Record{}, err
	}
	r.Label = &Label{Kind: LabelTip, Board: &p, Tip: &p, Segment: r.Board().SegmentAt(p).Name}
	d.save(r)
	return *r, nil
}

// SetSegment labels a record with only its segment, as the scores name them (T20, S5, 25, Bull, …).
func (d *Dataset) SetSegment(id, segment string) (Record, error) {
	if !validSegment(segment) {
		return Record{}, fmt.Errorf("vision: no segment %q", segment)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	r, err := d.find(id)
	if err != nil {
		return Record{}, err
	}
	r.Label = &Label{Kind: LabelSegment, Segment: segment}
	d.save(r)
	return *r, nil
}

func validSegment(s string) bool {
	if s == "25" || s == "Bull" {
		return true
	}
	var bed byte
	var n int
	if _, err := fmt.Sscanf(s, "%c%d", &bed, &n); err != nil || fmt.Sprintf("%c%d", bed, n) != s {
		return false
	}
	return (bed == 'S' || bed == 'D' || bed == 'T' || bed == 'M') && n >= 1 && n <= 20
}

// SetOnsets records when each camera first saw the record's change.
func (d *Dataset) SetOnsets(id string, ms []int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r, err := d.find(id); err == nil {
		r.OnsetMs = ms
		d.save(r)
	}
}

// Mark labels a record a miss, a bounce-out, not a dart or a takeout, or clears its label (kind "").
func (d *Dataset) Mark(id, kind string) (Record, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r, err := d.find(id)
	if err != nil {
		return Record{}, err
	}
	switch kind {
	case LabelMiss:
		r.Label = &Label{Kind: LabelMiss, Segment: "Miss"}
	case LabelNoDart, LabelTakeout, LabelBounce:
		r.Label = &Label{Kind: kind}
	case "":
		r.Label = nil
	default:
		return Record{}, fmt.Errorf("vision: no label kind %q", kind)
	}
	d.save(r)
	return *r, nil
}

// tipOfClicks is the mean board position of the clicks.
func tipOfClicks(clicks []Click, homs []vision.Homography) (vision.Point, error) {
	var sum vision.Point
	for _, c := range clicks {
		inv, err := homs[c.Cam].Inverse()
		if err != nil {
			return vision.Point{}, err
		}
		p := inv.Apply(c.Pixel)
		sum.X, sum.Y = sum.X+p.X, sum.Y+p.Y
	}
	n := float64(len(clicks))
	return vision.Point{X: sum.X / n, Y: sum.Y / n}, nil
}

// Board is the board's rings when r was recorded.
func (r Record) Board() vision.Rings {
	if r.Rings != nil {
		return *r.Rings
	}
	return vision.StandardRings
}

// ErrorMM is how far the detector's tip is from the label's, in millimetres; NaN when either has no tip.
func (r Record) ErrorMM() float64 {
	if r.Detected == nil || r.Label == nil || r.Label.Tip == nil {
		return math.NaN()
	}
	return math.Hypot(r.Detected.Tip.X-r.Label.Tip.X, r.Detected.Tip.Y-r.Label.Tip.Y) * vision.MMPerUnit
}

func (d *Dataset) find(id string) (*Record, error) {
	for _, r := range d.records {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, fmt.Errorf("vision: no record %q", id)
}

// save writes r's record.json. Under mu.
func (d *Dataset) save(r *Record) {
	if d.dir == "" {
		return
	}
	raw, _ := json.MarshalIndent(r, "", "  ")
	if err := os.WriteFile(filepath.Join(d.dir, r.ID, "record.json"), raw, 0o644); err != nil {
		d.fail(err)
	}
}

func (d *Dataset) fail(err error) {
	if d.Fail != nil {
		d.Fail(err)
	}
}
