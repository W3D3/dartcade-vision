package vision

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dartcade/bridge/internal/differ"
	"dartcade/bridge/internal/schema"
)

// A recorded visit, replayed from disk through the camera source: two darts, a hand pulling them,
// the empty board again.
func TestCameraSourceReplaysAVisit(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	rig := SynthRig(320, 180)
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
	det, _ := NewDetector(calibrations(rig), StandardRings)
	out := make(chan []differ.Event, 16)
	tr := NewTracker(det)
	tr.MotionShare = 0.0005 // at 320×180 a dart is a smaller share of the board than at 720p
	if err := (CameraSource{Shots: replay, Tracker: tr}).Run(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	var got []string
	for batch := range out {
		for _, e := range batch {
			s := e.Kind
			if d, ok := e.Data.(*schema.DartDetectedData); ok {
				s += fmt.Sprintf(" %d %s", d.Index, d.Dart.Segment.Name)
			}
			got = append(got, s)
		}
	}
	want := []string{"visit.opened", "dart.detected 0 T20", "dart.detected 1 D16", "takeout.started", "takeout.finished"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("events %q, want %q", got, want)
	}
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
