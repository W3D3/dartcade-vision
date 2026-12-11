// Command dartcade-vision-station is the station: the board's cameras, their calibration, the
// tracker and a local page to watch what it scores, label it, and record a dataset. It needs the
// cameras to itself: nothing else may hold them. `dartcade-vision-station label DIR` is a page to
// label a recorded dataset. `dartcade-vision-station report BENCH_OUT DIR` writes a page of the
// darts the bench got wrong.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/W3D3/dartcade-vision/go/station"
	"github.com/W3D3/dartcade-vision/go/vision"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "label" {
		runLabel(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "report" {
		if len(os.Args) != 4 {
			fatal("usage: dartcade-vision-station report BENCH_OUT DIR")
		}
		if err := station.WriteReport(os.Args[2], os.Args[3]); err != nil {
			fatal("writing the report", "err", err)
		}
		slog.Info("report written", "page", filepath.Join(os.Args[3], "index.html"))
		return
	}
	runStation(os.Args[1:])
}

func fatal(msg string, args ...any) {
	slog.Error(msg, args...)
	os.Exit(1)
}

func runStation(args []string) {
	fs := flag.NewFlagSet("dartcade-vision-station", flag.ExitOnError)
	list := fs.Bool("list", false, "List the cameras and exit")
	listen := fs.String("listen", "localhost:8077", "Address of the local page (use :8077 to reach it from the network)")
	cameras := fs.String("cameras", "", "Comma-separated cameras as --list shows their input (default: all)")
	size := fs.String("size", "1280x720", "Capture size")
	fps := fs.Int("fps", 30, "Shots per second (15 if the machine struggles)")
	calPath := fs.String("calibration", defaultCalibration(), "The cameras' calibration file")
	record := fs.String("record", "", "Dataset directory to record every dart's before and after frames and its label in (default: keep them in memory)")
	noLock := fs.Bool("no-lock", false, "Leave exposure and white balance on automatic")
	threshold := fs.Int("threshold", 25, "Gray levels a pixel must change by to count as changed, for motion, the empty board and when each camera saw a dart (dartcade-vision finds the dart itself)")
	motion := fs.Float64("motion", 0.2, "Percent of the board's pixels that must change between two shots for something to have moved")
	detector := fs.String("detector", "", "Path of the dartcade-vision binary (default: next to this one, else on the PATH)")
	synthetic := fs.Bool("synthetic", false, "Three made-up cameras instead of the real ones, a dart landing every few seconds; their calibration is temporary unless --calibration is given")
	fs.Parse(args)
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var s vision.Size
	if _, err := fmt.Sscanf(*size, "%dx%d", &s.Width, &s.Height); err != nil {
		fatal("bad --size", "size", *size)
	}
	s.FPS = *fps
	bin, err := findDetector(*detector)
	if err != nil && !*list {
		fatal(err.Error())
	}
	tuning := station.Tuning{Threshold: uint8(*threshold), MotionShare: *motion / 100, Detector: bin}
	var devs []vision.Device
	var cams []*vision.Camera
	if *synthetic {
		if set["list"] || set["cameras"] {
			fatal("--synthetic makes up its own cameras: drop --list and --cameras")
		}
		if !set["calibration"] { // made-up cameras must not overwrite the real board's calibration
			dir, err := os.MkdirTemp("", "dartcade-vision-station-")
			if err != nil {
				fatal("making a directory for the synthetic calibration", "err", err)
			}
			defer os.RemoveAll(dir)
			*calPath = filepath.Join(dir, "vision.json")
		}
		if !set["motion"] {
			tuning.MotionShare = 0.0005 // a synthetic dart is thinner than a real one
		}
		cams, *noLock = synthCameras(ctx, s), true
	} else {
		if devs, err = vision.ListDevices(ctx); err != nil {
			fatal("listing the cameras", "err", err)
		}
		if *list {
			for _, d := range devs {
				fmt.Println(d.Input)
			}
			return
		}
		if devs, err = pickDevices(devs, *cameras); err != nil {
			fatal(err.Error())
		}
		cams = make([]*vision.Camera, len(devs))
		for i, d := range devs {
			if cams[i], err = vision.OpenCamera(ctx, d, s); err != nil {
				fatal("opening a camera", "input", d.Input, "err", err)
			}
			slog.Info("camera open", "cam", i, "input", d.Input)
		}
	}
	data, err := station.OpenDataset(*record)
	if err != nil {
		fatal("opening the dataset", "err", err)
	}
	st, err := station.NewStation(cams, *calPath, data, tuning)
	if err != nil {
		fatal("starting the station", "err", err)
	}
	if !*noLock {
		time.Sleep(3 * time.Second) // let the automatics settle on the lighting first
		for i, d := range devs {
			restore, summary, err := vision.LockSettings(d)
			defer restore()
			if err != nil {
				summary = "settings not locked: " + err.Error()
			}
			st.Locks[i] = summary
			slog.Info("camera settings", "cam", i, "settings", summary)
		}
	}

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fatal("listening", "err", err)
	}
	srv := &http.Server{Handler: st.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()
	slog.Info("station page", "url", "http://"+ln.Addr().String(), "calibration", st.CalPath, "dataset", *record)
	if err := st.Run(ctx, time.Second/time.Duration(*fps)); err != nil && ctx.Err() == nil {
		slog.Error("station stopped", "err", err)
	}
	data.Wait() // the last records' frames, so none is left half written
}

// findDetector is the dartcade-vision binary: path if given, else the one next to this binary, else
// the one on the PATH.
func findDetector(path string) (string, error) {
	if path != "" {
		found, err := exec.LookPath(path)
		if err != nil {
			return "", fmt.Errorf("--detector: %w", err)
		}
		return found, nil
	}
	if self, err := os.Executable(); err == nil {
		if next, err := exec.LookPath(filepath.Join(filepath.Dir(self), "dartcade-vision")); err == nil {
			return next, nil
		}
	}
	if found, err := exec.LookPath("dartcade-vision"); err == nil {
		return found, nil
	}
	return "", errors.New("no dartcade-vision binary next to this one or on the PATH (--detector)")
}

// defaultCalibration is vision.json where dartcade's bridge keeps its config: $DARTCADE_CONFIG_DIR,
// else dartcade in the user's config directory, else the working directory.
func defaultCalibration() string {
	if dir := os.Getenv("DARTCADE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "vision.json")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "vision.json"
	}
	return filepath.Join(dir, "dartcade", "vision.json")
}

// pickDevices is the cameras named in list (comma-separated inputs), or all of them.
func pickDevices(all []vision.Device, list string) ([]vision.Device, error) {
	if list == "" {
		if len(all) == 0 {
			return nil, errors.New("no cameras found (dartcade-vision-station --list)")
		}
		return all, nil
	}
	var out []vision.Device
	for _, in := range strings.Split(list, ",") {
		found := false
		for _, d := range all {
			if d.Input == strings.TrimSpace(in) {
				out, found = append(out, d), true
			}
		}
		if !found {
			return nil, fmt.Errorf("no camera %q (dartcade-vision-station --list)", in)
		}
	}
	return out, nil
}

// runLabel is `dartcade-vision-station label DIR`: a page to label a recorded dataset.
func runLabel(args []string) {
	fs := flag.NewFlagSet("dartcade-vision-station label", flag.ExitOnError)
	listen := fs.String("listen", "localhost:8078", "Address of the labelling page")
	fs.Parse(args)
	if fs.NArg() != 1 {
		fatal("usage: dartcade-vision-station label [--listen addr] DIR")
	}
	if _, err := os.Stat(filepath.Join(fs.Arg(0), "dataset.json")); err != nil {
		fatal("not a dataset recorded by dartcade-vision-station --record", "dir", fs.Arg(0))
	}
	ds, err := station.OpenDataset(fs.Arg(0))
	if err != nil {
		fatal("opening the dataset", "err", err)
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fatal("listening", "err", err)
	}
	slog.Info("labelling page", "url", "http://"+ln.Addr().String(), "records", len(ds.Records()))
	srv := &http.Server{Handler: station.LabelHandler(ds), ReadHeaderTimeout: 5 * time.Second}
	if err := srv.Serve(ln); err != nil {
		fatal("serving", "err", err)
	}
}
