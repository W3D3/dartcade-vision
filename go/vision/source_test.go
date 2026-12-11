package vision

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A recorded visit, replayed from disk through the camera source: two darts, a hand pulling them,
// the empty board again.
func TestCameraSourceReplaysAVisit(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	rig := SynthRig(1280, 720)
	t20, d16 := SynthDart{Tip: Point{0.02, 0.6}}, SynthDart{Tip: Point{-0.789, -0.573}, Turn: 0.2}
	var shots [][]*image.Gray
	add := func(n int, views func() []*image.Gray) {
		for range n {
			shots = append(shots, views())
		}
	}
	add(4, func() []*image.Gray { return render(rig, nil, rng) })
	add(4, func() []*image.Gray { return render(rig, []SynthDart{t20}, rng) })
	add(4, func() []*image.Gray { return render(rig, []SynthDart{t20, d16}, rng) })
	add(6, func() []*image.Gray { // a hand stays a while
		views := make([]*image.Gray, len(rig))
		for i, c := range rig {
			views[i] = c.RenderHand([]SynthDart{t20}, rng)
		}
		return views
	})
	add(4, func() []*image.Gray { return render(rig, nil, rng) })

	dir := t.TempDir()
	for s, views := range shots {
		for c, v := range views {
			writePNG(t, filepath.Join(dir, fmt.Sprintf("%04d-%d.png", s, c)), v)
		}
	}
	replay, err := OpenReplay(dir)
	if err != nil {
		t.Fatal(err)
	}
	replay.Interval = time.Second / 15 // the shots above come in fours: 0.27 s each
	det := newDetector(t, rig)
	out := make(chan []Event, 16)
	tr := NewTracker(det)
	tr.MotionShare = 0.0005 // a synthetic dart is thinner than a real one
	if err := (CameraSource{Shots: replay, Tracker: tr}).Run(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	var got []string
	for batch := range out {
		for _, e := range batch {
			if e.Kind == MotionChanged {
				continue
			}
			s := e.Kind
			if e.Kind == DartDetected {
				s += fmt.Sprintf(" %d %s", e.Index, e.Dart.Segment.Name)
			}
			got = append(got, s)
		}
	}
	want := []string{"visit.opened", "dart.detected 0 T20", "dart.detected 1 D16", "takeout.started", "takeout.finished"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("events %q, want %q", got, want)
	}
}

// The source says what moves whenever that changes, from the first shot on: waiting for the empty
// board, a dart landing, a hand that becomes a takeout, the board still again.
func TestCameraSourceReportsMotion(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	rig := SynthRig(640, 360)
	det, _ := NewDetector(calibrations(rig), StandardRings, "")
	t20 := SynthDart{Tip: Point{0.02, 0.6}}
	det.Locator = func(_, _, _ []*image.Gray) (Point, []Sighting, Outcome) { return t20.Tip, nil, Landed }
	var shots shotList
	at := time.Unix(0, 0)
	add := func(n int, views func() []*image.Gray) {
		for range n {
			at = at.Add(time.Second / 15)
			shots = append(shots, Shot{At: at, View: views()})
		}
	}
	add(4, func() []*image.Gray { return render(rig, nil, rng) })
	add(4, func() []*image.Gray { return render(rig, []SynthDart{t20}, rng) })
	add(6, func() []*image.Gray {
		views := make([]*image.Gray, len(rig))
		for i, c := range rig {
			views[i] = c.RenderHand([]SynthDart{t20}, rng)
		}
		return views
	})
	add(4, func() []*image.Gray { return render(rig, nil, rng) })

	out := make(chan []Event, 64)
	if err := (CameraSource{Shots: &shots, Tracker: NewTracker(det)}).Run(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	var got []string
	for batch := range out {
		for i, e := range batch {
			if e.Kind == MotionChanged {
				if i != len(batch)-1 {
					t.Errorf("motion %s is not its batch's last event", e.Motion)
				}
				got = append(got, string(e.Motion))
			}
		}
	}
	want := []string{"waiting", "stable", "dart", "stable", "hand", "takeout", "stable"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("motion %q, want %q", got, want)
	}
}

type shotList []Shot

func (l *shotList) Next() (Shot, error) {
	if len(*l) == 0 {
		return Shot{}, io.EOF
	}
	s := (*l)[0]
	*l = (*l)[1:]
	return s, nil
}

func TestOpenReplayRefusesAMissingCamera(t *testing.T) {
	dir := t.TempDir()
	img := image.NewGray(image.Rect(0, 0, 4, 4))
	writePNG(t, filepath.Join(dir, "0001-0.png"), img)
	writePNG(t, filepath.Join(dir, "0001-2.png"), img)
	if _, err := OpenReplay(dir); err == nil {
		t.Error("opened a shot without camera 1")
	}
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
