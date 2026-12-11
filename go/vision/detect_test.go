package vision

import (
	"image"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// newDetector is a detector over rig's cameras that locates darts with the dartcade-vision binary at
// DARTCADE_VISION_BIN. Without it the test is skipped, except in CI, which builds the binary first.
func newDetector(t *testing.T, rig []*SynthCamera) *Detector {
	t.Helper()
	bin := os.Getenv("DARTCADE_VISION_BIN")
	if bin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("DARTCADE_VISION_BIN not set")
		}
		t.Skip("DARTCADE_VISION_BIN not set: the dartcade-vision binary locates the darts")
	}
	det, err := NewDetector(calibrations(rig), StandardRings, bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(det.Close)
	return det
}

func render(rig []*SynthCamera, darts []SynthDart, rng *rand.Rand) []*image.Gray {
	views := make([]*image.Gray, len(rig))
	for i, c := range rig {
		views[i] = c.Render(darts, 1, 2, rng)
	}
	return views
}

func calibrations(rig []*SynthCamera) []Homography {
	hs := make([]Homography, len(rig))
	for i, c := range rig {
		hs[i] = c.Board
	}
	return hs
}

func TestAssessConfidence(t *testing.T) {
	cams := func(tips ...Point) []Sighting {
		var out []Sighting
		for i, c := range tips {
			out = append(out, Sighting{Cam: i, Tip: c})
		}
		return out
	}
	mm := func(x float64) float64 { return x / MMPerUnit }
	for _, c := range []struct {
		name string
		seen []Sighting
		want string
	}{
		{"three cameras together", cams(Point{0, 0.6}, Point{mm(2), 0.6}, Point{0, 0.6 + mm(2)}), Sure},
		{"two cameras together", cams(Point{0, 0.6}, Point{mm(1), 0.6}), Sure},
		{"together but on the treble's edge", cams(Point{0, 0.585}, Point{mm(1), 0.585}, Point{0, 0.585}), Likely},
		{"together but beside a radial wire", cams(Point{0.6 * math.Sin(0.15), 0.6 * math.Cos(0.15)}, Point{0.6 * math.Sin(0.15), 0.6 * math.Cos(0.15)}), Likely},
		{"one across the wire", cams(Point{0, 0.6}, Point{0, 0.6}, Point{0, 0.58 - mm(1)}), Likely},
		{"cameras far apart", cams(Point{0, 0.6}, Point{mm(25), 0.6}, Point{0, 0.6}), Unsure},
		{"no two in its segment", cams(Point{0.2, 0.55}, Point{-0.2, 0.55}, Point{0, 0.6}), Unsure},
	} {
		if _, got := StandardRings.Assess(c.seen[0].Tip, c.seen); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// A dartcade-vision that dies is started again on the next dart, and the page is told.
func TestLocateRestartsADeadBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binary is a shell script")
	}
	dir := t.TempDir()
	starts := filepath.Join(dir, "starts")
	bin := filepath.Join(dir, "dartcade-vision")
	script := "#!/bin/sh\necho >> " + starts + "\nread config\necho '{\"v\": 1, \"ready\": true}'\n" // then exits
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	det, err := NewDetector([]Homography{{1, 0, 0, 0, 1, 0, 0, 0, 1}}, StandardRings, bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(det.Close)
	var failed []error
	det.Fail = func(err error) { failed = append(failed, err) }
	frame := []*image.Gray{image.NewGray(image.Rect(0, 0, 4, 4))}
	for range 2 {
		if _, _, found := det.Locate(frame, frame, frame); found != Nothing {
			t.Fatal("a dead binary located a dart")
		}
	}
	if raw, _ := os.ReadFile(starts); len(raw) != 2 {
		t.Errorf("started %d times, want 2", len(raw))
	}
	if len(failed) != 2 {
		t.Errorf("page told %v, want both failures", failed)
	}
}

// The binary's bounce, a change where no camera saw a dart land, is a bounce-out.
func TestLocateReportsABounceOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binary is a shell script")
	}
	bin := filepath.Join(t.TempDir(), "dartcade-vision")
	// One 4×4 camera: a request is its empty, before and after frames, 48 bytes
	script := "#!/bin/sh\nread config\necho '{\"v\": 1, \"ready\": true}'\nhead -c 48 > /dev/null\n" +
		"echo '{\"result\": \"bounce\", \"cameras\": [{\"saw\": \"change\", \"added_px\": 0, \"removed_px\": 300}]}'\ncat > /dev/null\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	det, err := NewDetector([]Homography{{1, 0, 0, 0, 1, 0, 0, 0, 1}}, StandardRings, bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(det.Close)
	frame := []*image.Gray{image.NewGray(image.Rect(0, 0, 4, 4))}
	if _, seen, found := det.Locate(frame, frame, frame); found != Bounced || len(seen) != 0 {
		t.Errorf("found %s with %d sightings, want a bounce-out with none", found, len(seen))
	}
}
