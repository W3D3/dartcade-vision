package station

import (
	"bytes"
	"image"
	"os"
	"testing"

	"github.com/W3D3/dartcade-vision/go/vision"
)

// How often the intrusion rules (see vision.Tracker) would fire on a recorded dataset, where no one
// cheated: on each change in a visit (a dart moved: Parts both out and in), and where the board
// changed between two records, the takeout that ended the visit as Tracker.giveUp judges it (Detector.Intrusion). The dataset
// holds settled changes, not the shots between them, so a takeout here is the board the last dart
// left against the next visit's first: also any reset or restart between them. DARTCADE_DATASET
// names the dataset; without it the test is skipped.
func TestIntrusionRulesOnARecordedDataset(t *testing.T) {
	dir := os.Getenv("DARTCADE_DATASET")
	if dir == "" {
		t.Skip("DARTCADE_DATASET not set")
	}
	ds, err := OpenDataset(dir)
	if err != nil {
		t.Fatal(err)
	}
	var empty, prevAfter []*image.Gray
	var changes, moved, takeouts, unchanged, flagged int
	for _, r := range ds.Records() {
		before, after, err := ds.Frames(r.ID)
		if err != nil {
			t.Fatal(err)
		}
		det, err := vision.NewDetector(r.Homographies, r.Board(), "")
		if err != nil {
			t.Fatal(err)
		}
		// Not the last change's board: the visit ended between. Unless nothing dart-sized changed: then
		// the recording tracker re-took the empty board with the darts in it (a reset, a restart),
		// and the visit's empty board still holds.
		if prevAfter != nil && len(prevAfter) == len(before) && !samePixels(prevAfter, before) && nothingMoved(det, prevAfter, before, empty) {
			unchanged++
		} else if prevAfter == nil || !samePixels(prevAfter, before) {
			if prevAfter != nil && empty != nil && len(prevAfter) == len(before) {
				takeouts++
				if flag := det.Intrusion(prevAfter, before, empty); flag != "" {
					flagged++
					t.Logf("takeout before %s flagged: %s", r.ID, flag)
				}
			}
			empty = before
		}
		changes++
		if out, in := det.Parts(before, after, empty); out && in && !samePixels(before, empty) {
			moved++
			kind := "-"
			if r.Label != nil {
				kind = r.Label.Kind
			}
			t.Logf("%s (index %d, label %s): a dart moved", r.ID, r.Index, kind)
		}
		prevAfter = after
	}
	t.Logf("%d changes: %d flagged as a dart moved", changes, moved)
	t.Logf("%d takeouts (the board changed between two records): %d flagged; %d breaks with nothing dart-sized changed, not judged", takeouts, flagged, unchanged)
}

func samePixels(a, b []*image.Gray) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !bytes.Equal(a[i].Pix, b[i].Pix) {
			return false
		}
	}
	return true
}

func nothingMoved(det *vision.Detector, before, after, empty []*image.Gray) bool {
	out, in := det.Parts(before, after, empty)
	return !out && !in
}
