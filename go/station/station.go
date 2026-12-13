package station

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/W3D3/dartcade-vision/go/detect"
	"github.com/W3D3/dartcade-vision/go/vision"
)

// Station is the detector on a board: the cameras, the tracker and a local web page to calibrate
// the cameras, watch what it scores and label it (`dartcade-vision-station`). Every settled change goes into
// a Dataset, kept in memory or, with a directory, recorded. Nothing leaves the machine: the page is
// served on the address given.
type Station struct {
	Cams    []*vision.Camera
	Locks   []string // per camera, what LockSettings said
	CalPath string
	Data    *Dataset
	tuning  Tuning
	Out     chan<- []vision.Event // optional: where the events go

	mu      sync.Mutex
	cal     vision.Calibration
	tracker *vision.Tracker
	homs    []vision.Homography // the tracker's calibrations
	det     *vision.Detector
	log     []string
	visit   []VisitDart            // the darts scored in the current (or, until the next first dart, the last) visit
	lastErr atomic.Pointer[string] // written from the dataset's background writes too, so no mu
	stepMs  float64                // how long a shot takes to process, smoothed
	gapMs   float64                // the time between shots, smoothed: above 1000/fps the tracker falls behind
	lastAt  time.Time
}

// VisitDart is a dart of the visit as the scoreboard shows it.
type VisitDart struct {
	Record     string  `json:"record"`
	Segment    string  `json:"segment"`
	Score      int     `json:"score"`
	Confidence string  `json:"confidence"`
	SpreadMM   float64 `json:"spreadMm"`
	Labelled   bool    `json:"labelled"` // Segment and Score are a person's label
}

// visitView is the scoreboard: each dart as labelled if a person labelled it, else as detected.
func (s *Station) visitView() []VisitDart {
	labels := map[string]*Label{}
	for _, r := range s.Data.Records() {
		labels[r.ID] = r.Label
	}
	out := make([]VisitDart, len(s.visit))
	for i, d := range s.visit {
		out[i] = d
		switch l := labels[d.Record]; {
		case l == nil:
		case l.Kind == LabelTip || l.Kind == LabelSegment:
			out[i].Segment, out[i].Score, out[i].Labelled = l.Segment, scoreOf(l.Segment), true
		case l.Kind == LabelMiss:
			out[i].Segment, out[i].Score, out[i].Labelled = "Miss", 0, true
		case l.Kind == LabelBounce:
			out[i].Segment, out[i].Score, out[i].Labelled = "bounce-out", 0, true
		case l.Kind == LabelTakeout:
			out[i].Segment, out[i].Score, out[i].Labelled = "takeout", 0, true
		default:
			out[i].Segment, out[i].Score, out[i].Labelled = "no dart", 0, true
		}
	}
	return out
}

// scoreOf is a segment's score by its name (T20, S5, 25, Bull, M5).
func scoreOf(name string) int {
	switch name {
	case "Bull":
		return 50
	case "25":
		return 25
	}
	var bed byte
	var n int
	if _, err := fmt.Sscanf(name, "%c%d", &bed, &n); err != nil {
		return 0
	}
	return map[byte]int{'S': 1, 'D': 2, 'T': 3}[bed] * n
}

// Tuning overrides the detector's and tracker's defaults; a zero field keeps the default.
type Tuning struct {
	Threshold   uint8   // Detector.Threshold
	MotionShare float64 // Tracker.MotionShare
	Detector    string  // the dartcade-vision binary, which locates the darts and calibrates (required)
}

// NewStation loads the calibration at calPath and records into data.
func NewStation(cams []*vision.Camera, calPath string, data *Dataset, tuning Tuning) (*Station, error) {
	if tuning.Detector == "" {
		return nil, errors.New("station: no dartcade-vision binary")
	}
	cal, err := vision.LoadCalibration(calPath)
	if err != nil {
		return nil, err
	}
	s := &Station{Cams: cams, CalPath: calPath, Data: data, cal: cal, Locks: make([]string, len(cams)), tuning: tuning, log: []string{}}
	data.Fail = s.fail
	s.rebuild()
	return s, nil
}

// Run takes a shot every interval and scores it until ctx ends or a camera stops.
func (s *Station) Run(ctx context.Context, interval time.Duration) error {
	live := vision.NewLive(ctx, s.Cams, interval)
	for {
		shot, err := live.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			s.fail(err)
			return err
		}
		s.mu.Lock()
		var evs []vision.Event
		started := time.Now()
		if s.tracker != nil {
			evs = s.tracker.Step(shot)
		}
		smooth := func(avg *float64, v float64) { *avg = *avg*0.9 + v*0.1 }
		smooth(&s.stepMs, float64(time.Since(started).Microseconds())/1000)
		if !s.lastAt.IsZero() {
			smooth(&s.gapMs, float64(shot.At.Sub(s.lastAt).Microseconds())/1000)
		}
		s.lastAt = shot.At
		for _, e := range evs {
			s.note(e.Kind)
		}
		s.mu.Unlock()
		if s.Out != nil && len(evs) > 0 {
			s.Out <- evs
		}
	}
}

// rebuild makes the tracker from the calibration, if every camera has one for its size. Under mu.
func (s *Station) rebuild() {
	s.tracker = nil
	if s.det != nil {
		s.det.Close()
		s.det = nil
	}
	hs := make([]vision.Homography, len(s.Cams))
	for i, c := range s.Cams {
		cc, ok := s.cal.For(c)
		if !ok {
			return
		}
		hs[i] = cc.Board
	}
	rings := s.cal.Board()
	det, err := vision.NewDetector(hs, rings, s.tuning.Detector)
	if err != nil {
		s.fail(err)
		return
	}
	det.Fail = s.fail
	if s.tuning.Threshold > 0 {
		det.Threshold = s.tuning.Threshold
	}
	s.det, s.tracker, s.homs = det, vision.NewTracker(det), hs
	if s.tuning.MotionShare > 0 {
		s.tracker.MotionShare = s.tuning.MotionShare
	}
	s.tracker.OnChange = func(index int, before, after []*image.Gray, tip vision.Point, seen []vision.Sighting, found bool, clip []vision.Shot) {
		var got *Detection
		if found {
			spread, level := rings.Assess(tip, seen)
			got = &Detection{Tip: tip, Segment: rings.SegmentAt(tip).Name, Sightings: seen, SpreadMM: spread, Confidence: level}
		}
		rec := s.Data.Add(time.Now(), index, hs, rings, before, after, got, clip)
		if on := det.Onsets(clip); len(on) > 0 {
			s.Data.SetOnsets(rec.ID, on)
			if slices.Max(on)-slices.Min(on) > 100 || slices.Contains(on, -1) {
				s.note(fmt.Sprintf("cameras saw %s at different times (ms per camera): %v", rec.ID, on))
			}
		}
		if found {
			if index == 0 {
				s.visit = nil
			}
			d := rings.DartAt(tip)
			s.visit = append(s.visit, VisitDart{Record: rec.ID, Segment: d.Segment.Name, Score: d.Score, Confidence: got.Confidence, SpreadMM: got.SpreadMM})
		}
		if !found {
			s.note("a change no dart was found in")
		}
	}
}

func (s *Station) note(line string) {
	s.log = append(s.log, time.Now().Format("15:04:05.000")+" "+line)
	if len(s.log) > 50 {
		s.log = s.log[len(s.log)-50:]
	}
}

func (s *Station) fail(err error) {
	msg := err.Error()
	s.lastErr.Store(&msg)
}

func writePNGFile(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, img); err != nil { // lossless, and quick
		f.Close()
		return err
	}
	return f.Close()
}

// Handler is the page and its API.
func (s *Station) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", page("station.html"))
	mux.HandleFunc("GET /cam/{i}", func(w http.ResponseWriter, r *http.Request) {
		cam, ok := s.camera(r.PathValue("i"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		img, _ := cam.Latest()
		if img == nil {
			http.Error(w, "no frame yet", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		jpeg.Encode(w, img, &jpeg.Options{Quality: 80})
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		q := r.URL.Query()
		writeJSON(w, s.state(max(0, page), q.Get("darts") == "1", q.Get("select")))
	})
	// The camera's latest frame calibrated from five clicks by hand (on vision.CalibrationPoints), or
	// from a click on the 20's bed in the empty board, or with no click from the camera's calibration
	// so far (409 without one). A calibration that fails is refused (422 with why and what was found)
	// and the old one kept.
	mux.HandleFunc("POST /api/calibrate", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Cam    int            `json:"cam"`
			Clicks []vision.Point `json:"clicks"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		s.calibrateOne(w, body.Cam, detect.CalibrateCamera{Clicks: toDetect(body.Clicks)}, body.Clicks)
	})
	mux.HandleFunc("POST /api/autocalibrate", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Cam    int           `json:"cam"`
			Twenty *vision.Point `json:"twenty"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if body.Twenty != nil {
			twenty := detect.Point(*body.Twenty)
			s.calibrateOne(w, body.Cam, detect.CalibrateCamera{Twenty: &twenty}, []vision.Point{*body.Twenty})
			return
		}
		if body.Cam < 0 || body.Cam >= len(s.Cams) {
			http.Error(w, "no such camera", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		cc, ok := s.cal.For(s.Cams[body.Cam])
		s.mu.Unlock()
		if !ok {
			http.Error(w, "not calibrated before: click the 20", http.StatusConflict)
			return
		}
		previous := [9]float64(cc.Board)
		s.calibrateOne(w, body.Cam, detect.CalibrateCamera{Previous: &previous}, nil)
	})
	// The board's rings and every camera's calibration, fitted together on the empty board
	mux.HandleFunc("POST /api/fit-board", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		homs, rings, ready := slices.Clone(s.homs), s.cal.Board(), s.tracker != nil
		s.mu.Unlock()
		if !ready {
			http.Error(w, "calibrate every camera first", http.StatusConflict)
			return
		}
		views, err := s.stills(15)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		cams := make([]detect.CalibrateCamera, len(views))
		for i, v := range views {
			h := [9]float64(homs[i])
			cams[i] = detect.CalibrateCamera{Frame: v, Homography: &h}
		}
		fits, measured, err := detect.Calibrate(s.tuning.Detector, cams, detect.Rings(rings), true)
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.note("fitting the board refused: " + err.Error())
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		rings = vision.Rings(measured)
		cal := s.cal
		cal.Rings = &rings
		line := fmt.Sprintf("board fitted: treble %.1f–%.1f mm, double %.1f–170 mm, outer bull %.1f mm;", rings.Single*vision.MMPerUnit, rings.Treble*vision.MMPerUnit, rings.Outer*vision.MMPerUnit, rings.Bull25*vision.MMPerUnit)
		for i, c := range s.Cams {
			cc, _ := cal.For(c)
			cc.Board, cc.ErrorPx, cc.ErrorMM, cc.Edges = vision.Homography(fits[i].Homography), fits[i].ErrorPx, fits[i].ErrorMM, fits[i].Points
			cal = cal.With(cc, c.Size)
			line += fmt.Sprintf(" camera %d %.2f px", i, cc.ErrorPx)
		}
		if err := cal.Save(s.CalPath); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.cal = cal
		s.rebuild()
		s.note(line)
		writeJSON(w, rings)
	})
	mux.HandleFunc("POST /api/missed", func(w http.ResponseWriter, _ *http.Request) {
		views := make([]*image.Gray, len(s.Cams))
		for i, c := range s.Cams {
			if views[i], _ = c.Latest(); views[i] == nil {
				http.Error(w, "no frame yet", http.StatusServiceUnavailable)
				return
			}
		}
		s.mu.Lock()
		if s.tracker == nil {
			s.mu.Unlock()
			http.Error(w, "not calibrated", http.StatusConflict)
			return
		}
		shot := vision.Shot{At: time.Now(), View: views}
		before, index, evs, ok := s.tracker.Missed(shot)
		if !ok {
			s.mu.Unlock()
			http.Error(w, "the board isn't in play (waiting for the empty board or a takeout)", http.StatusConflict)
			return
		}
		rec := s.Data.Add(shot.At, index, s.homs, s.cal.Board(), before, views, nil, nil)
		if index == 0 {
			s.visit = nil
		}
		s.visit = append(s.visit, VisitDart{Record: rec.ID, Segment: "?"})
		s.note(fmt.Sprintf("a missed dart added: %s", rec.ID))
		s.mu.Unlock()
		if s.Out != nil && len(evs) > 0 {
			s.Out <- evs
		}
		writeJSON(w, rec)
	})
	mux.HandleFunc("POST /api/reset", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.tracker != nil {
			s.tracker.Reset()
		}
		s.visit = nil
		s.note("reset: waiting for the empty board")
		w.WriteHeader(http.StatusNoContent)
	})
	labelRoutes(mux, s.Data)
	return mux
}

// calibrateOne calibrates camera i on its latest frame with dartcade-vision, keeps the calibration
// and answers with it. clicks are what the person clicked, kept with it.
func (s *Station) calibrateOne(w http.ResponseWriter, i int, cam detect.CalibrateCamera, clicks []vision.Point) {
	if i < 0 || i >= len(s.Cams) {
		http.Error(w, "no such camera", http.StatusBadRequest)
		return
	}
	if cam.Frame, _ = s.Cams[i].Latest(); cam.Frame == nil {
		http.Error(w, "no frame yet", http.StatusServiceUnavailable)
		return
	}
	s.mu.Lock()
	rings := s.cal.Board()
	s.mu.Unlock()
	fits, _, err := detect.Calibrate(s.tuning.Detector, []detect.CalibrateCamera{cam}, detect.Rings(rings), false)
	if err != nil {
		s.mu.Lock()
		s.note(fmt.Sprintf("camera %d: calibration failed: %s", i, err))
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	fit := fits[0]
	if fit.Error != "" {
		s.mu.Lock()
		s.note(fmt.Sprintf("camera %d: calibration refused: %s", i, fit.Error))
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		json.NewEncoder(w).Encode(map[string]any{"error": fit.Error, "edges": fit.Points, "errorPx": fit.ErrorPx})
		return
	}
	s.keep(w, i, vision.CameraCalibration{
		Device: s.Cams[i].Device.Input, Clicks: clicks, Board: vision.Homography(fit.Homography),
		ErrorPx: fit.ErrorPx, ErrorMM: fit.ErrorMM, Edges: fit.Points,
	})
}

func toDetect(ps []vision.Point) []detect.Point {
	out := make([]detect.Point, len(ps))
	for i, p := range ps {
		out[i] = detect.Point(p)
	}
	return out
}

// keep saves cc as camera i's calibration and answers with it.
func (s *Station) keep(w http.ResponseWriter, i int, cc vision.CameraCalibration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cal := s.cal.With(cc, s.Cams[i].Size)
	if err := cal.Save(s.CalPath); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.cal = cal
	s.rebuild()
	how := "by hand"
	if cc.Edges > 0 && len(cc.Clicks) == 0 {
		how = fmt.Sprintf("automatically on %d edges, the 20 where it was", cc.Edges)
	} else if cc.Edges > 0 {
		how = fmt.Sprintf("automatically on %d edges", cc.Edges)
	}
	s.note(fmt.Sprintf("camera %d calibrated %s: %.1f px, %.1f mm", i, how, cc.ErrorPx, cc.ErrorMM))
	writeJSON(w, cc)
}

// stills is each camera's mean of its next n frames (half a second at 30 a second): sensor noise
// averages out, so the board must stay still meanwhile.
func (s *Station) stills(n int) ([]*image.Gray, error) {
	views := make([]*image.Gray, len(s.Cams))
	for i, c := range s.Cams {
		var shots []vision.Shot
		var last time.Time
		for deadline := time.Now().Add(3 * time.Second); len(shots) < n; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				return nil, fmt.Errorf("camera %d: only %d frames in 3 s", i, len(shots))
			}
			if img, at := c.Latest(); img != nil && at != last {
				last = at
				shots = append(shots, vision.Shot{View: []*image.Gray{img}})
			}
		}
		views[i] = vision.Average(shots)[0]
	}
	return views, nil
}

func (s *Station) camera(i string) (*vision.Camera, bool) {
	n, err := strconv.Atoi(i)
	if err != nil || n < 0 || n >= len(s.Cams) {
		return nil, false
	}
	return s.Cams[n], true
}

type camState struct {
	Name       string             `json:"name"`
	Width      int                `json:"width"`
	Height     int                `json:"height"`
	Lock       string             `json:"lock"`
	Frame      bool               `json:"frame"`
	DelayMs    int64              `json:"delayMs"` // how far behind its frames arrive; 0: unknown
	Calibrated bool               `json:"calibrated"`
	Homography *vision.Homography `json:"homography,omitempty"`
	ErrorPx    float64            `json:"errorPx"`
	ErrorMM    float64            `json:"errorMm"`
	Edges      int                `json:"edges"`      // > 0: calibrated automatically, on this many edges
	Remembered bool               `json:"remembered"` // calibrated automatically with no click: the 20 where the one before had it
}

// autoWarnPx is the fit above which the page asks to check an automatic calibration by eye: good
// fits on real cameras miss their edges by 0.7–1.1 px, dartcade-vision refuses past 1.25 px.
const autoWarnPx = 1.0

// pageSize is how many records a page of the vision page's table holds.
const pageSize = 15

// state is what the page shows: the cameras, the tracker, and one page of the records, newest
// first (only those with a dart found or labelled, with darts), plus the newest record overall and
// the selected one with its page (-1: not in the table).
func (s *Station) state(page int, darts bool, selected string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	cams := make([]camState, len(s.Cams))
	for i, c := range s.Cams {
		img, _ := c.Latest()
		cams[i] = camState{Name: c.Device.Name, Width: c.Size.Width, Height: c.Size.Height, Lock: s.Locks[i], Frame: img != nil, DelayMs: c.Delay().Milliseconds()}
		if cc, ok := s.cal.For(c); ok {
			cams[i].Calibrated, cams[i].Homography, cams[i].ErrorPx, cams[i].ErrorMM, cams[i].Edges = true, &cc.Board, cc.ErrorPx, cc.ErrorMM, cc.Edges
			cams[i].Remembered = cc.Edges > 0 && len(cc.Clicks) == 0
		}
	}
	everything := s.Data.Records()
	var latest *Record
	if len(everything) > 0 {
		latest = &everything[len(everything)-1]
	}
	var all []Record // newest first
	var sel *Record
	selPage := -1
	for i := len(everything) - 1; i >= 0; i-- {
		r := everything[i]
		if r.ID == selected {
			sel = &everything[i]
		}
		if !darts || r.Detected != nil || r.Label != nil && r.Label.Kind != LabelNoDart && r.Label.Kind != LabelTakeout {
			if r.ID == selected {
				selPage = len(all) / pageSize
			}
			all = append(all, r)
		}
	}
	status, phase := "uncalibrated", "not calibrated: calibrate every camera"
	if s.tracker != nil {
		status, phase = s.tracker.Phase()
	}
	return map[string]any{
		"cams": cams, "status": status, "phase": phase, "log": s.log, "error": s.lastError(), "visit": s.visitView(), "stepMs": s.stepMs, "gapMs": s.gapMs,
		"records": pageOf(all, page), "total": len(all), "page": page, "pageSize": pageSize, "latest": latest, "rings": s.cal.Board(),
		"selected": sel, "selectedPage": selPage,
		"targets": vision.CalibrationPoints(), "autoWarnPx": autoWarnPx,
	}
}

func (s *Station) lastError() string {
	if p := s.lastErr.Load(); p != nil {
		return *p
	}
	return ""
}

// pageOf is one page of all, never nil (the page reads an empty list, not null).
func pageOf(all []Record, page int) []Record {
	from := min(page*pageSize, len(all))
	return append([]Record{}, all[from:min(from+pageSize, len(all))]...)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(v); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}
