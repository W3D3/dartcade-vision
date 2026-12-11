package station

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/W3D3/dartcade-vision/go/vision"
)

// reportPage is the report's index.html: its data, then the page built from ui/ (a classic
// script, since a page opened from disk can't load modules).
const reportPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Vision bench report</title>
<link rel="stylesheet" href="report.css">
</head>
<body>
<script>window.REPORT = {{DATA}}</script>
<script src="report.js"></script>
</body>
</html>
`

// WriteReport writes a page to look through the darts the detector got wrong into dir, from the
// report.json the bench wrote into benchOut: index.html with the summary and every wrong dart (its
// cameras' after frames and board view, the label, the detector's tip and each camera's), its
// script and styles, and the images it shows. Opened from disk, no server.
func WriteReport(benchOut, dir string) error {
	raw, err := os.ReadFile(filepath.Join(benchOut, "report.json"))
	if err != nil {
		return err
	}
	var report struct {
		Summary string `json:"summary"`
		Total   int    `json:"total"`
		Wrong   []struct {
			ID           string              `json:"id"`
			Dir          string              `json:"dir"` // the dataset's record, with its frames
			Label        string              `json:"label"`
			Segment      string              `json:"segment"`
			Verdict      string              `json:"verdict"`
			Found        bool                `json:"found"`
			LabelTip     *vision.Point       `json:"labelTip"`
			Tip          *vision.Point       `json:"tip"`
			Sightings    []vision.Sighting   `json:"sightings"`
			Homographies []vision.Homography `json:"homographies"`
			Rings        vision.Rings        `json:"rings"`
			Board        string              `json:"board"`
			Frames       []string            `json:"frames"`
		} `json:"wrong"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		return fmt.Errorf("vision: %s: %w", filepath.Join(benchOut, "report.json"), err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for i := range report.Wrong {
		r := &report.Wrong[i]
		var before, after []*image.Gray
		for cam := range r.Homographies {
			b, err := vision.ReadGray(filepath.Join(r.Dir, fmt.Sprintf("before-%d.png", cam)))
			if err != nil {
				return err
			}
			a, err := vision.ReadGray(filepath.Join(r.Dir, fmt.Sprintf("after-%d.png", cam)))
			if err != nil {
				return err
			}
			before, after = append(before, b), append(after, a)
		}
		r.Board = r.ID + "-board.png"
		if err := writePNGFile(filepath.Join(dir, r.Board), vision.BoardView(before, after, r.Homographies, boardViewSize)); err != nil {
			return err
		}
		for cam, img := range after {
			name := fmt.Sprintf("%s-after-%d.jpg", r.ID, cam)
			if err := writeJPEGFile(filepath.Join(dir, name), img); err != nil {
				return err
			}
			r.Frames = append(r.Frames, name)
		}
	}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	data = bytes.ReplaceAll(data, []byte("</"), []byte(`<\/`)) // inside a <script>
	for _, name := range []string{"report.js", "report.css"} {
		built, err := fs.ReadFile(ui, name)
		if err != nil {
			return fmt.Errorf("vision: the pages aren't built into this station (npm run build in ui/): %w", err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), built, 0o644); err != nil {
			return err
		}
	}
	page := strings.Replace(reportPage, "{{DATA}}", string(data), 1)
	return os.WriteFile(filepath.Join(dir, "index.html"), []byte(page), 0o644)
}
