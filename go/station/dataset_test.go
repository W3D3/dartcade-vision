package vision

import (
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A dataset recorded from the synthetic rig: one dart, its frames written (Add writes them in the
// background, record.json last).
func recordOne(t *testing.T, dir string, tip Point) (*Dataset, Record, []*SynthCamera) {
	t.Helper()
	rng := rand.New(rand.NewPCG(21, 22))
	rig := SynthRig(320, 180)
	ds, err := OpenDataset(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := ds.Add(time.Now(), 0, calibrations(rig), StandardRings, render(rig, nil, rng), render(rig, []SynthDart{{Tip: tip}}, rng), nil, nil)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if files, _ := filepath.Glob(filepath.Join(dir, rec.ID, "*")); len(files) == 7 {
			return ds, *rec, rig
		}
	}
	t.Fatal("frames not written")
	return nil, Record{}, nil
}

func TestClicksMakeTheLabel(t *testing.T) {
	tip := Point{-0.4, 0.3}
	ds, rec, rig := recordOne(t, t.TempDir(), tip)
	// Camera 0 a pixel off one way, camera 1 a pixel off the other: the label is their mean
	px0, px1 := rig[0].Board.Apply(tip), rig[1].Board.Apply(tip)
	if _, err := ds.Click(rec.ID, 0, Point{px0.X + 1, px0.Y}); err != nil {
		t.Fatal(err)
	}
	got, err := ds.Click(rec.ID, 1, Point{px1.X - 1, px1.Y})
	if err != nil {
		t.Fatal(err)
	}
	// A pixel at 320×180 is about 2 mm on the board
	if mm := math.Hypot(got.Label.Tip.X-tip.X, got.Label.Tip.Y-tip.Y) * MMPerUnit; mm > 2.5 || got.Label.Segment != StandardRings.SegmentAt(tip).Name {
		t.Errorf("label %+v, %.2f mm off", got.Label, mm)
	}
	// A second click on camera 0 replaces its first
	got, _ = ds.Click(rec.ID, 0, px0)
	if len(got.Label.Clicks) != 2 {
		t.Errorf("clicks %+v", got.Label.Clicks)
	}
	if _, err := ds.Click(rec.ID, 7, px0); err == nil {
		t.Error("clicked a camera the record doesn't have")
	}
	// Marked a miss, then cleared
	if got, _ = ds.Mark(rec.ID, LabelMiss); got.Label.Kind != LabelMiss || got.Label.Clicks != nil {
		t.Errorf("miss %+v", got.Label)
	}
	if got, _ = ds.Mark(rec.ID, LabelBounce); got.Label.Kind != LabelBounce {
		t.Errorf("bounce-out %+v", got.Label)
	}
	if got, _ = ds.Mark(rec.ID, LabelTakeout); got.Label.Kind != LabelTakeout {
		t.Errorf("takeout %+v", got.Label)
	}
	if got, _ = ds.Mark(rec.ID, ""); got.Label != nil {
		t.Errorf("cleared %+v", got.Label)
	}
}

func TestLabelPageServesARecordedDataset(t *testing.T) {
	ds, rec, rig := recordOne(t, t.TempDir(), Point{0.02, 0.6})
	srv := httptest.NewServer(LabelHandler(ds))
	defer srv.Close()
	get := func(path string) (int, string) {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	if code, body := get("/api/records"); code != 200 || !strings.Contains(body, rec.ID) {
		t.Errorf("records: %d %s", code, body)
	}
	// The newest frames come from memory (a JPEG) before they are written, older ones from their PNG
	if code, body := get("/rec/" + rec.ID + "/after/2"); code != 200 || !strings.HasPrefix(body, "\xff\xd8") && !strings.HasPrefix(body, "\x89PNG") {
		t.Errorf("frame: %d", code)
	}
	for _, path := range []string{"/rec/..%2Fdataset.json/after/0", "/rec/" + rec.ID + "/record.json/0", "/rec/nope/after/0"} {
		if code, _ := get(path); code != 404 {
			t.Errorf("%s: %d, want 404", path, code)
		}
	}
	post(t, srv.URL+"/api/click", map[string]any{"id": rec.ID, "cam": 2, "pixel": rig[2].Board.Apply(Point{0.02, 0.6})})
	if got := ds.Records()[0].Label; got == nil || got.Segment != "T20" {
		t.Errorf("label %+v", got)
	}
}

func TestBoardClickAndTypedSegment(t *testing.T) {
	ds, rec, rig := recordOne(t, t.TempDir(), Point{0.02, 0.6})
	ds.Click(rec.ID, 0, rig[0].Board.Apply(Point{0.02, 0.6}))
	got, err := ds.ClickBoard(rec.ID, Point{0, 0.97})
	if err != nil || got.Label.Segment != "D20" || got.Label.Clicks != nil || *got.Label.Tip != (Point{0, 0.97}) {
		t.Errorf("board click %+v %v", got.Label, err)
	}
	// A camera click after a board click starts the camera clicks afresh
	if got, _ = ds.Click(rec.ID, 1, rig[1].Board.Apply(Point{0.02, 0.6})); got.Label.Board != nil || len(got.Label.Clicks) != 1 {
		t.Errorf("camera click after the board %+v", got.Label)
	}
	for _, seg := range []string{"T20", "S1", "D16", "25", "Bull", "M5"} {
		if got, err = ds.SetSegment(rec.ID, seg); err != nil || got.Label.Kind != LabelSegment || got.Label.Tip != nil {
			t.Errorf("segment %s: %+v %v", seg, got.Label, err)
		}
	}
	for _, seg := range []string{"T21", "X5", "t20", "S05", "", "50"} {
		if _, err := ds.SetSegment(rec.ID, seg); err == nil {
			t.Errorf("took segment %q", seg)
		}
	}
}

// The board view of a dart: each camera's change in its own colour, white where they all meet,
// which is the tip; one camera's barrel, away from the tip, in that camera's colour only.
func TestBoardViewMeetsAtTheTip(t *testing.T) {
	rng := rand.New(rand.NewPCG(41, 42))
	rig := SynthRig(640, 360)
	tip := Point{-0.3, 0.25}
	view := BoardView(render(rig, nil, rng), render(rig, []SynthDart{{Tip: tip}}, rng), calibrations(rig), 600)
	at := func(p Point) (r, g, b uint8) {
		c := view.RGBAAt(int(300+p.X*200), int(300-p.Y*200))
		return c.R, c.G, c.B
	}
	// Brightest white near the tip (the tip itself is a pixel's edge)
	best := 0
	for dx := -0.02; dx <= 0.02; dx += 0.005 {
		for dy := -0.02; dy <= 0.02; dy += 0.005 {
			r, g, b := at(Point{tip.X + dx, tip.Y + dy})
			best = max(best, int(min(r, g, b)))
		}
	}
	if best < 150 {
		t.Errorf("no white near the tip (best %d)", best)
	}
	// Up camera 0's barrel, mapped back onto the board: red only
	inv, _ := rig[0].Board.Inverse()
	px := rig[0].Board.Apply(tip)
	r, g, b := at(inv.Apply(Point{px.X + rig[0].Lean.X*12, px.Y + rig[0].Lean.Y*12}))
	if r < 150 || g > 120 || b > 120 {
		t.Errorf("camera 0's barrel is (%d, %d, %d), want red", r, g, b)
	}
}

// The board view is served from memory for a dataset that isn't recorded to disk.
func TestBoardViewWithoutRecording(t *testing.T) {
	rng := rand.New(rand.NewPCG(51, 52))
	rig := SynthRig(320, 180)
	ds, _ := OpenDataset("")
	rec := ds.Add(time.Now(), 0, calibrations(rig), StandardRings, render(rig, nil, rng), render(rig, []SynthDart{{Tip: Point{0, 0.6}}}, rng), nil, nil)
	srv := httptest.NewServer(LabelHandler(ds))
	defer srv.Close()
	res, err := http.Get(srv.URL + "/rec/" + rec.ID + "/board")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(string(body), "\x89PNG") {
		t.Errorf("board view: %d", res.StatusCode)
	}
}
