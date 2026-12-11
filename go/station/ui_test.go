package station

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// needPages skips a test of the built pages in a station built without them, except in CI, which
// builds them first.
func needPages(t *testing.T) {
	t.Helper()
	if _, err := fs.Stat(ui, "station.html"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("the vision pages aren't built: npm run build in ui/")
		}
		t.Skip("the vision pages aren't built: npm run build in ui/")
	}
}

// Each page loads its built script from the station, which serves it from the embedded build.
func TestPagesServeTheirScripts(t *testing.T) {
	needPages(t)
	data, _ := OpenDataset("")
	st, err := NewStation(nil, t.TempDir()+"/vision.json", data, Tuning{Detector: "dartcade-vision"}) // not run: no camera
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, script string
		srv          *httptest.Server
	}{
		{"station", "/assets/station.js", httptest.NewServer(st.Handler())},
		{"labeller", "/assets/label.js", httptest.NewServer(LabelHandler(data))},
	} {
		defer c.srv.Close()
		page := get(t, c.srv.URL+"/")
		if !strings.Contains(page, `src="`+c.script+`"`) {
			t.Errorf("%s page doesn't load %s:\n%s", c.name, c.script, page)
		}
		if js := get(t, c.srv.URL+c.script); !strings.Contains(js, "import") {
			t.Errorf("%s: %s is %q", c.name, c.script, js[:min(len(js), 80)])
		}
	}
}

func get(t *testing.T, url string) string {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("%s: %s", url, res.Status)
	}
	return string(body)
}
