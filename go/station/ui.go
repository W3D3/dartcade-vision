package vision

import (
	"embed"
	"io/fs"
	"net/http"
)

// The pages, built from bridge/vision-ui (`npm run build` there) before the bridge. They aren't
// committed: a bridge built without them serves missing.html instead.
//
//go:embed ui
var uiBuild embed.FS

var ui, _ = fs.Sub(uiBuild, "ui")

// page serves one of the built pages, or says how to build them.
func page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(ui, name); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			name = "missing.html"
		}
		http.ServeFileFS(w, r, ui, name)
	}
}
