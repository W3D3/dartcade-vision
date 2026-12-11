package station

import (
	"context"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/W3D3/dartcade-vision/go/vision"
)

// Not a test: the vision page with three synthetic cameras, to work on the page without a board
// (ui/README.md). It serves on VISION_SERVE until interrupted, uncalibrated at first,
// and throws a dart every few seconds, three a visit, then pulls them out. The calibration and the
// recorded dataset go to VISION_SERVE_DIR (default: a temporary directory).
//
//	VISION_SERVE=localhost:8177 go test ./internal/vision -run TestServeSynthStation -count=1 -timeout 0
func TestServeSynthStation(t *testing.T) {
	addr := os.Getenv("VISION_SERVE")
	if addr == "" {
		t.Skip("set VISION_SERVE=localhost:8177 to serve the page with synthetic cameras")
	}
	dir := os.Getenv("VISION_SERVE_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	rig := vision.SynthRig(1280, 720)
	frames := make([]atomic.Pointer[[]byte], len(rig))
	show := func(darts []vision.SynthDart, hand bool) {
		for i, rc := range rig {
			rng := rand.New(rand.NewPCG(uint64(i), uint64(len(darts))))
			img := rc.Render(darts, 1, 2, rng)
			if hand {
				img = rc.RenderHand(darts, rng)
			}
			frames[i].Store(&img.Pix)
		}
	}
	show(nil, false)
	cams := make([]*vision.Camera, len(rig))
	for i := range rig {
		r, w := io.Pipe()
		cams[i] = vision.ReadCamera(vision.Device{Name: fmt.Sprintf("synthetic camera %d", i), Input: fmt.Sprint("synth", i)}, vision.Size{Width: 1280, Height: 720, FPS: 30}, r)
		go func() {
			for ctx.Err() == nil {
				w.Write(*frames[i].Load())
				time.Sleep(33 * time.Millisecond)
			}
			w.Close()
		}()
	}
	go func() {
		rng := rand.New(rand.NewPCG(1, 2))
		var darts []vision.SynthDart
		for tick := time.NewTicker(4 * time.Second); ctx.Err() == nil; <-tick.C {
			if len(darts) == 3 {
				show(darts, true)
				time.Sleep(1500 * time.Millisecond)
				darts = nil
			} else {
				r, a := 0.9*math.Sqrt(rng.Float64()), rng.Float64()*2*math.Pi
				darts = append(darts, vision.SynthDart{Tip: vision.Point{X: r * math.Cos(a), Y: r * math.Sin(a)}, Turn: rng.Float64() - 0.5})
			}
			show(darts, false)
		}
	}()

	data, err := OpenDataset(filepath.Join(dir, "dataset"))
	if err != nil {
		t.Fatal(err)
	}
	// A synthetic dart is thinner than a real one: a smaller change counts as motion
	st, err := NewStation(cams, filepath.Join(dir, "vision.json"), data, Tuning{MotionShare: 0.0005})
	if err != nil {
		t.Fatal(err)
	}
	for i, rc := range rig {
		var clicks []vision.Point
		for _, p := range vision.CalibrationPoints() {
			clicks = append(clicks, rc.Board.Apply(p))
		}
		t.Logf("camera %d: the 20 at %v, the clicks by hand at %v", i, rc.Project(vision.Point{X: 0, Y: 0.78}), clicks)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: st.Handler()}
	go srv.Serve(ln)
	defer srv.Close()
	t.Logf("the vision page: http://%s, calibration and dataset in %s", addr, dir)
	st.Run(ctx, time.Second/30)
	data.Wait()
}
