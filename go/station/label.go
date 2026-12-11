package station

import (
	"image/jpeg"
	"image/png"
	"net/http"
	"slices"
	"strconv"

	"github.com/W3D3/dartcade-vision/go/vision"
)

// LabelHandler is `dartcade-vision-station label`: a page to label a recorded dataset at a desk, after the
// throwing. Served locally like the station's page.
func LabelHandler(ds *Dataset) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", page("label.html"))
	mux.HandleFunc("GET /api/records", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, ds.Records())
	})
	labelRoutes(mux, ds)
	return mux
}

// boardViewSize is the board view's width and height in pixels.
const boardViewSize = 720

// labelRoutes are what both pages share: their scripts and styles, and the label API (a click on
// a camera or the board view, a typed segment, a mark, a recorded frame, the board view).
func labelRoutes(mux *http.ServeMux, ds *Dataset) {
	mux.Handle("GET /assets/", http.FileServerFS(ui))
	mux.HandleFunc("GET /rec/{id}/board", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		before, after, err := ds.Frames(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		var homs []vision.Homography
		for _, rec := range ds.Records() {
			if rec.ID == id {
				homs = rec.Homographies
			}
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "max-age=86400") // a record's frames never change
		png.Encode(w, vision.BoardView(before, after, homs, boardViewSize))
	})
	mux.HandleFunc("POST /api/board-click", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID  string       `json:"id"`
			Tip vision.Point `json:"tip"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		rec, err := ds.ClickBoard(body.ID, body.Tip)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, rec)
	})
	mux.HandleFunc("POST /api/segment", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID      string `json:"id"`
			Segment string `json:"segment"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		rec, err := ds.SetSegment(body.ID, body.Segment)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, rec)
	})
	mux.HandleFunc("POST /api/click", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID    string       `json:"id"`
			Cam   int          `json:"cam"`
			Pixel vision.Point `json:"pixel"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		rec, err := ds.Click(body.ID, body.Cam, body.Pixel)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, rec)
	})
	mux.HandleFunc("POST /api/mark", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		rec, err := ds.Mark(body.ID, body.Kind)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, rec)
	})
	mux.HandleFunc("GET /rec/{id}/{phase}/{cam}", func(w http.ResponseWriter, r *http.Request) {
		id, phase := r.PathValue("id"), r.PathValue("phase")
		cam, err := strconv.Atoi(r.PathValue("cam"))
		known := slices.ContainsFunc(ds.Records(), func(rec Record) bool { return rec.ID == id })
		if err != nil || !known || phase != "before" && phase != "after" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "max-age=86400")       // a record's frames never change
		if img := ds.recentFrame(id, phase, cam); img != nil { // the newest may not be written yet
			w.Header().Set("Content-Type", "image/jpeg")
			jpeg.Encode(w, img, &jpeg.Options{Quality: 90})
			return
		}
		if ds.Dir() == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		http.ServeFile(w, r, ds.FramePath(id, phase, cam))
	})
}
