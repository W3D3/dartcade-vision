package vision

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// On a recorded dataset (VISION_DATASET: a `bridge vision` dataset directory, read only): each
// camera calibrated automatically from its empty board, the click on the 20 taken where the
// recorded calibration puts the middle of the 20's bed, and the darts' tips the cameras saw mapped
// through the recorded calibrations and through the new ones. With no labels, how far apart the
// cameras put the same tip says how well they agree (lower is better). Skipped without a dataset.
func TestAutoCalibrateOnRecordedFrames(t *testing.T) {
	dir := os.Getenv("VISION_DATASET")
	if dir == "" {
		t.Skip("VISION_DATASET not set")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*", "record.json"))
	slices.Sort(paths)
	var recs []Record
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var r Record
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
	var empties []Record // before the first dart of a visit, the board is empty
	for _, r := range recs {
		if r.Index == 0 {
			empties = append(empties, r)
		}
	}
	if len(empties) == 0 {
		t.Fatal("no record of a first dart, so no empty board")
	}
	// apart is the most two calibrations put the double ring apart, in pixels.
	apart := func(a, b Homography) float64 {
		var most float64
		for t := 0.0; t < 2*math.Pi; t += math.Pi / 90 {
			p, q := a.Apply(Point{math.Cos(t), math.Sin(t)}), b.Apply(Point{math.Cos(t), math.Sin(t)})
			most = math.Max(most, math.Hypot(p.X-q.X, p.Y-q.Y))
		}
		return most
	}
	clicked, auto := empties[0].Homographies, make([]Homography, len(empties[0].Homographies))
	for cam, h := range clicked {
		var refused int
		var fits, drift []float64
		for i, e := range empties {
			img, err := readGray(filepath.Join(dir, e.ID, fmt.Sprintf("before-%d.png", cam)))
			if err != nil {
				t.Fatal(err)
			}
			got, stats, err := AutoCalibrate(img, h.Apply(Point{0, 0.78}), StandardRings)
			if i == 0 {
				auto[cam] = got // used for the tips below, refused or not
			}
			if err != nil {
				refused++
				continue
			}
			fits = append(fits, stats.ErrorPx)
			drift = append(drift, apart(got, auto[cam]))
		}
		t.Logf("camera %d: on %d empty boards, %d refused; fit median %.2f px; double ring %.1f px from the clicked one, the others within %.1f px of the first",
			cam, len(empties), refused, median(fits), apart(auto[cam], h), slices.Max(drift))
		if refused > len(empties)/4 {
			t.Errorf("camera %d: %d of %d refused", cam, refused, len(empties))
		}
	}
	for _, c := range []struct {
		name string
		homs []Homography
	}{{"clicked", clicked}, {"auto", auto}} {
		var spreads []float64
		for _, r := range recs {
			if r.Detected == nil || len(r.Detected.Sightings) < 2 {
				continue
			}
			var tips []Point
			for _, s := range r.Detected.Sightings {
				inv, err := c.homs[s.Cam].Inverse()
				if err != nil {
					t.Fatal(err)
				}
				tips = append(tips, inv.Apply(s.Pixel))
			}
			var worst float64 // the farthest apart two cameras put the tip
			for i := range tips {
				for j := i + 1; j < len(tips); j++ {
					worst = math.Max(worst, math.Hypot(tips[i].X-tips[j].X, tips[i].Y-tips[j].Y)*MMPerUnit)
				}
			}
			spreads = append(spreads, worst)
		}
		var sum float64
		for _, s := range spreads {
			sum += s
		}
		slices.Sort(spreads)
		t.Logf("%s: tips seen by 2+ cameras %d, farthest apart: median %.2f mm, mean %.2f mm, 90th percentile %.2f mm",
			c.name, len(spreads), median(spreads), sum/float64(len(spreads)), spreads[len(spreads)*9/10])
	}
}
