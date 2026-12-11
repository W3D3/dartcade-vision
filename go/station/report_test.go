package station

import (
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The page of one wrong dart, from a bench's report.json and its record's frames.
func TestWriteReport(t *testing.T) {
	needPages(t)
	rec, bench, out := t.TempDir(), t.TempDir(), t.TempDir()
	for _, name := range []string{"before-0.png", "after-0.png"} {
		if err := writePNGFile(filepath.Join(rec, name), image.NewGray(image.Rect(0, 0, 64, 48))); err != nil {
			t.Fatal(err)
		}
	}
	report := `{"summary": "all 2 labelled changes, 50.0% right\n", "total": 2, "wrong": [{
		"id": "20261209-174949-0050", "dir": ` + strings.ReplaceAll(`"`+rec+`"`, `\`, `\\`) + `,
		"label": "T20", "segment": "S5", "found": true, "verdict": "detected S5, label T20, 80.0 mm off",
		"labelTip": {"X": 0, "Y": 0.6}, "tip": {"X": 0.2, "Y": -0.5},
		"sightings": [{"Cam": 0, "Tip": {"X": 0.2, "Y": -0.5}, "Pixel": {"X": 36, "Y": 34}}],
		"homographies": [[20, 0, 32, 0, -20, 24, 0, 0, 1]],
		"rings": {"bull50": 0.037, "bull25": 0.094, "single": 0.582, "treble": 0.629, "outer": 0.953}}]}`
	if err := os.WriteFile(filepath.Join(bench, "report.json"), []byte(report), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteReport(bench, out); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"report.js", "report.css", "20261209-174949-0050-board.png", "20261209-174949-0050-after-0.jpg"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Error(err)
		}
	}
	page, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	_, data, _ := strings.Cut(string(page), "window.REPORT = ")
	data, _, _ = strings.Cut(data, "</script>")
	var got struct {
		Total int
		Wrong []struct {
			Verdict, Board string
			Frames         []string
			Sightings      []struct{ Cam int }
		}
	}
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatalf("the page's data: %v\n%s", err, data)
	}
	if got.Total != 2 || len(got.Wrong) != 1 {
		t.Fatalf("got %+v", got)
	}
	w := got.Wrong[0]
	if w.Verdict != "detected S5, label T20, 80.0 mm off" || w.Board != "20261209-174949-0050-board.png" ||
		len(w.Frames) != 1 || w.Frames[0] != "20261209-174949-0050-after-0.jpg" || len(w.Sightings) != 1 {
		t.Errorf("the page's dart: %+v", w)
	}
}
