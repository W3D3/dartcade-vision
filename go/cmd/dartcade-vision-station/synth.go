package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"sync/atomic"
	"time"

	"github.com/W3D3/dartcade-vision/go/vision"
)

// synthCameras is three made-up cameras of size s on one board, for working on the station without
// a board. A dart lands every few seconds, three a visit, then a hand pulls them out.
func synthCameras(ctx context.Context, s vision.Size) []*vision.Camera {
	rig := vision.SynthRig(s.Width, s.Height)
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
	for i, rc := range rig {
		r, w := io.Pipe()
		cams[i] = vision.ReadCamera(vision.Device{Name: fmt.Sprintf("synthetic camera %d", i), Input: fmt.Sprint("synth", i)}, s, r)
		go func() {
			for ctx.Err() == nil {
				w.Write(*frames[i].Load())
				time.Sleep(time.Second / time.Duration(s.FPS))
			}
			w.Close()
		}()
		var clicks []vision.Point
		for _, p := range vision.CalibrationPoints() {
			clicks = append(clicks, rc.Board.Apply(p))
		}
		slog.Info("synthetic camera", "cam", i, "twenty", rc.Project(vision.Point{X: 0, Y: 0.78}), "clicks", clicks)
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
	return cams
}
