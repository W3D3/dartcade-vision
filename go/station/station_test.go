package station

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/W3D3/dartcade-vision/go/vision"
)

// The prototype as on a board, with synthetic frames streamed in place of ffmpeg's: calibrate each
// camera through the page's API, throw a dart, see it on the page, label it, find its recording.
func TestStationScoresAndRecordsADart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig := vision.SynthRig(1280, 720)
	var darts atomic.Pointer[[]vision.SynthDart]
	darts.Store(&[]vision.SynthDart{})
	cams := make([]*vision.Camera, len(rig))
	for i, rc := range rig {
		r, w := io.Pipe()
		cams[i] = vision.ReadCamera(vision.Device{Name: fmt.Sprint("cam", i), Input: fmt.Sprint("cam", i)}, vision.Size{Width: 1280, Height: 720, FPS: 30}, r)
		go func() {
			rng := rand.New(rand.NewPCG(uint64(i), 9))
			var shown *[]vision.SynthDart
			var frame []byte
			for ctx.Err() == nil {
				if now := darts.Load(); now != shown { // a 720p render is slow under -race: once per board
					shown, frame = now, rc.Render(*now, 1, 2, rng).Pix
				}
				w.Write(frame)
				time.Sleep(10 * time.Millisecond)
			}
			w.Close()
		}()
	}
	dir := t.TempDir()
	data, err := OpenDataset(filepath.Join(dir, "rec"))
	if err != nil {
		t.Fatal(err)
	}
	// A synthetic dart is thinner than a real one
	st, err := NewStation(cams, filepath.Join(dir, "state", "vision.json"), data, Tuning{MotionShare: 0.0005, Detector: detectorBin(t)}) // a state dir not made yet
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(st.Handler())
	defer srv.Close()
	ran := make(chan struct{})
	go func() { st.Run(ctx, 20*time.Millisecond); close(ran) }()
	t.Cleanup(func() { cancel(); <-ran; data.Wait() }) // before the temp dir goes

	for _, c := range cams { // calibrating needs a frame
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if img, _ := c.Latest(); img != nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("no frame")
			}
		}
	}
	for i, rc := range rig {
		var clicks []vision.Point
		for _, p := range vision.CalibrationPoints() {
			clicks = append(clicks, rc.Board.Apply(p))
		}
		post(t, srv.URL+"/api/calibrate", map[string]any{"cam": i, "clicks": clicks})
	}
	if cal, _ := vision.LoadCalibration(filepath.Join(dir, "state", "vision.json")); len(cal.Cameras) != 3 || cal.Cameras[2].ErrorPx > 1e-6 || cal.Cameras[2].Edges != 0 {
		t.Errorf("calibrated by hand: %+v", cal.Cameras)
	}
	// Fit board: the rings measured and every camera refitted on the board's edges
	post(t, srv.URL+"/api/fit-board", nil)
	if cal, _ := vision.LoadCalibration(filepath.Join(dir, "state", "vision.json")); cal.Rings == nil || math.Abs(cal.Rings.Treble-vision.StandardRings.Treble)*vision.MMPerUnit > 1 {
		t.Errorf("fitted rings %+v", cal.Rings)
	} else {
		for i, cc := range cal.Cameras {
			if off := errorAgainst(cc.Board, rig[i].Project); cc.Edges == 0 || off > 1.5 {
				t.Errorf("camera %d refitted on %d edges, %.2f px off", i, cc.Edges, off)
			}
		}
	}
	type state struct {
		Phase   string      `json:"phase"`
		Records []Record    `json:"records"`
		Visit   []VisitDart `json:"visit"`
		Cams    []camState  `json:"cams"`
	}
	waitFor := func(what string, ok func(state) bool) state {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			var s state
			res, err := http.Get(srv.URL + "/api/state")
			if err != nil {
				t.Fatal(err)
			}
			json.NewDecoder(res.Body).Decode(&s)
			res.Body.Close()
			if ok(s) {
				return s
			}
		}
		t.Fatalf("timed out waiting for %s", what)
		return state{}
	}
	s := waitFor("the empty board", func(s state) bool { return s.Phase == "ready: throw" })
	if !s.Cams[2].Calibrated {
		t.Errorf("camera 2: %+v", s.Cams[2])
	}

	tip := vision.Point{X: 0.02, Y: 0.6}
	darts.Store(&[]vision.SynthDart{{Tip: tip}})
	s = waitFor("the dart", func(s state) bool { return len(s.Records) == 1 })
	if d := s.Records[0].Detected; d == nil || d.Segment != "T20" || len(d.Sightings) != 3 {
		t.Errorf("dart %+v", d)
	}
	darts.Store(&[]vision.SynthDart{{Tip: tip}, {Tip: vision.Point{X: -0.789, Y: -0.573}, Turn: 0.2}})
	s = waitFor("the second dart", func(s state) bool { return len(s.Records) == 2 })
	// Newest first
	if d := s.Records[0].Detected; d == nil || d.Segment != "D16" || s.Records[0].Index != 1 {
		t.Errorf("second dart %+v", s.Records[0])
	}

	if len(s.Visit) != 2 || s.Visit[0].Segment != "T20" || s.Visit[0].Score != 60 || s.Visit[1].Segment != "D16" || s.Visit[1].Score != 32 || s.Visit[0].Confidence == "" { // the level itself: TestAssessConfidence
		t.Errorf("scoreboard %+v", s.Visit)
	}
	// A dart it didn't see: added by hand, on the scoreboard as "?" until labelled, then as labelled
	res, err := http.Post(srv.URL+"/api/missed", "application/json", nil)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("missed: %v %v", err, res.Status)
	}
	var missed Record
	json.NewDecoder(res.Body).Decode(&missed)
	res.Body.Close()
	s = waitFor("the missed dart", func(s state) bool { return len(s.Visit) == 3 })
	if s.Visit[2].Segment != "?" || missed.Index != 2 || missed.Detected != nil {
		t.Errorf("missed dart %+v, record %+v", s.Visit[2], missed)
	}
	post(t, srv.URL+"/api/segment", map[string]any{"id": missed.ID, "segment": "S5"})
	if s = waitFor("its label", func(s state) bool { return s.Visit[2].Labelled }); s.Visit[2].Segment != "S5" || s.Visit[2].Score != 5 {
		t.Errorf("labelled missed dart %+v", s.Visit[2])
	}
	post(t, srv.URL+"/api/reset", nil)
	if s = waitFor("the reset", func(s state) bool { return len(s.Visit) == 0 }); len(s.Records) != 3 {
		t.Errorf("reset dropped records: %d", len(s.Records))
	}
	first, second := s.Records[2].ID, s.Records[1].ID
	post(t, srv.URL+"/api/click", map[string]any{"id": first, "cam": 0, "pixel": rig[0].Board.Apply(tip)})
	post(t, srv.URL+"/api/click", map[string]any{"id": first, "cam": 1, "pixel": rig[1].Board.Apply(tip)})
	post(t, srv.URL+"/api/mark", map[string]any{"id": second, "kind": LabelMiss})

	data.Wait()
	all, _ := filepath.Glob(filepath.Join(data.Dir(), "*", "*"))
	files := slices.DeleteFunc(all, func(f string) bool { return strings.HasPrefix(filepath.Base(f), "clip-") })
	if len(files) != 21 { // per record: before and after of each camera, and record.json
		t.Errorf("recorded %v", files)
	}
	// What a later session (or the labelling page) reads back
	again, err := OpenDataset(data.Dir())
	if err != nil {
		t.Fatal(err)
	}
	recs := again.Records()
	if len(recs) != 3 || recs[0].Label == nil || len(recs[0].Label.Clicks) != 2 || recs[0].ErrorMM() > 2 || recs[1].Label == nil || recs[1].Label.Kind != LabelMiss {
		t.Errorf("read back %+v", recs)
	}
}

func post(t *testing.T, url string, body any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	res, err := http.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		msg, _ := io.ReadAll(res.Body)
		t.Fatalf("%s: %d %s", url, res.StatusCode, msg)
	}
}

// The table pages through the records, newest first, and can hide the changes with no dart in.
func TestStationPagesRecords(t *testing.T) {
	data, _ := OpenDataset("")
	st, err := NewStation(nil, filepath.Join(t.TempDir(), "vision.json"), data, Tuning{Detector: "dartcade-vision"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		var det *Detection
		if i%10 == 0 { // a dart now and then, glints in between
			det = &Detection{Segment: "T20"}
		}
		data.Add(time.Unix(int64(i), 0), 0, nil, vision.StandardRings, nil, nil, det, nil)
	}
	recs := data.Records()
	data.Mark(recs[5].ID, LabelMiss) // a labelled miss counts as a dart thrown
	data.Mark(recs[6].ID, LabelNoDart)
	type statePage struct {
		Records      []Record `json:"records"`
		Total        int      `json:"total"`
		Latest       *Record  `json:"latest"`
		Selected     *Record  `json:"selected"`
		SelectedPage int      `json:"selectedPage"`
	}
	get := func(n int, darts bool, sel ...string) statePage {
		raw, _ := json.Marshal(st.state(n, darts, strings.Join(sel, "")))
		var p statePage
		json.Unmarshal(raw, &p)
		return p
	}
	// A fresh station: empty lists, not null, for the page
	fresh, _ := NewStation(nil, filepath.Join(t.TempDir(), "vision.json"), &Dataset{}, Tuning{Detector: "dartcade-vision"})
	if raw, _ := json.Marshal(fresh.state(0, false, "")); !bytes.Contains(raw, []byte(`"log":[]`)) || !bytes.Contains(raw, []byte(`"records":[]`)) {
		t.Errorf("fresh state %s", raw)
	}
	if p := get(0, false); p.Total != 40 || len(p.Records) != pageSize || p.Records[0].ID != recs[39].ID || p.Latest.ID != recs[39].ID {
		t.Errorf("first page: total %d, %d records", p.Total, len(p.Records))
	}
	if p := get(2, false); len(p.Records) != 10 || p.Records[9].ID != recs[0].ID {
		t.Errorf("last page: %d records", len(p.Records))
	}
	if p := get(0, true); p.Total != 5 || p.Records[0].ID != recs[30].ID || p.Records[3].ID != recs[5].ID || p.Latest.ID != recs[39].ID {
		t.Errorf("darts only: total %d, %+v", p.Total, p.Records)
	}
	// A selected record comes with the page it is on, from any page; a glint the darts filter hides has none
	if p := get(0, false, recs[5].ID); p.Selected.ID != recs[5].ID || p.SelectedPage != 2 {
		t.Errorf("selected on page %d: %+v", p.SelectedPage, p.Selected)
	}
	if p := get(0, true, recs[7].ID); p.Selected.ID != recs[7].ID || p.SelectedPage != -1 {
		t.Errorf("hidden selection on page %d", p.SelectedPage)
	}
}

// Auto: a click on the 20 in the camera's latest frame calibrates it and saves it, and then so does
// no click (the 20 where that calibration had it, which no click can do before); a click on the 1
// is refused with what was found, and the calibration it had stays.
func TestStationAutoCalibrates(t *testing.T) {
	rc := vision.SynthRig(1280, 720)[0]
	r, w := io.Pipe()
	cam := vision.ReadCamera(vision.Device{Name: "cam0", Input: "cam0"}, vision.Size{Width: 1280, Height: 720, FPS: 30}, r)
	go w.Write(rc.Render(nil, 1, 2, rand.New(rand.NewPCG(5, 6))).Pix)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if img, _ := cam.Latest(); img != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no frame")
		}
	}
	data, _ := OpenDataset("")
	calPath := filepath.Join(t.TempDir(), "vision.json")
	st, err := NewStation([]*vision.Camera{cam}, calPath, data, Tuning{Detector: detectorBin(t)})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(st.Handler())
	defer srv.Close()

	noClick := func() *http.Response {
		raw, _ := json.Marshal(map[string]any{"cam": 0})
		res, err := http.Post(srv.URL+"/api/autocalibrate", "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	if res := noClick(); res.StatusCode != http.StatusConflict {
		t.Errorf("no click and no calibration before: %d", res.StatusCode)
	}
	post(t, srv.URL+"/api/autocalibrate", map[string]any{"cam": 0, "twenty": rc.Project(vision.Point{X: 0, Y: 0.78})})
	cal, err := vision.LoadCalibration(calPath)
	if err != nil || len(cal.Cameras) != 1 {
		t.Fatalf("saved %+v, %v", cal, err)
	}
	got := cal.Cameras[0]
	if off := errorAgainst(got.Board, rc.Project); got.Edges < 600 || off > 1.5 || len(got.Clicks) != 1 {
		t.Errorf("calibrated on %d edges, %.2f px off, clicks %v", got.Edges, off, got.Clicks)
	}

	// Again with no click: the 20 where that calibration had it
	if res := noClick(); res.StatusCode != http.StatusOK {
		t.Fatalf("no click after a calibration: %d", res.StatusCode)
	}
	cal, _ = vision.LoadCalibration(calPath)
	got = cal.Cameras[0]
	if off := errorAgainst(got.Board, rc.Project); got.Edges < 600 || off > 1.5 || len(got.Clicks) != 0 {
		t.Errorf("calibrated again on %d edges, %.2f px off, clicks %v", got.Edges, off, got.Clicks)
	}
	var state struct {
		Cams []struct {
			Remembered bool `json:"remembered"`
		} `json:"cams"`
	}
	res, err := http.Get(srv.URL + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(res.Body).Decode(&state)
	res.Body.Close()
	if len(state.Cams) != 1 || !state.Cams[0].Remembered {
		t.Errorf("state doesn't say the 20 was remembered: %+v", state)
	}

	raw, _ := json.Marshal(map[string]any{"cam": 0, "twenty": rc.Project(vision.Point{X: 0.28, Y: 0.72})})
	res, err = http.Post(srv.URL+"/api/autocalibrate", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var refused struct {
		Error string `json:"error"`
	}
	json.NewDecoder(res.Body).Decode(&refused)
	res.Body.Close()
	if res.StatusCode != http.StatusUnprocessableEntity || refused.Error == "" {
		t.Errorf("a click on the 1: %d %+v", res.StatusCode, refused)
	}
	if after, _ := vision.LoadCalibration(calPath); after.Cameras[0].Board != got.Board {
		t.Error("a refused calibration replaced the saved one")
	}
}
