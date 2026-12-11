# detect

The Go client for `dartcade-vision`, used by the station and, later, by dartcade's bridge. It is
plain Go with no cgo, so the bridge still builds with `CGO_ENABLED=0`. Only `dartcade-vision`
contains OpenCV, linked in statically.

`go/vision` already runs it: `vision.Detector.Locate` locates each dart with it, and the station
calibrates with `detect.Calibrate`. To use it directly:

1. Import `github.com/W3D3/dartcade-vision/go/detect`.
2. Ship the `dartcade-vision` binary next to your program. CI builds `dartcade-vision-<os>-<arch>`
   for the bridge's targets, and a `v*` tag attaches them to a release.
3. Start one detector per board. Pass each camera's homography (board to image), its frame size,
   and the board's rings:

   ```go
   det, err := detect.Start(bin, cams, detect.Rings(rings))
   ```

4. For each dart, call `det.Locate(empty, before, after)`. `empty` may be nil.

`Result.Result` is `dart` (with `Tip`, `Segment` and `Agreement` set), `bounce` or `none`.
`Segment` has the backend's `Segment` shape. `Result.Cameras` holds each camera's read, for the
debug views.

To calibrate, call `detect.Calibrate`:

```go
// one camera from a click on the 20's bed
fits, _, err := detect.Calibrate(bin, []detect.CalibrateCamera{{Frame: img, Twenty: &click}}, detect.Rings(rings), false)
// every camera refined and the rings measured
fits, rings, err := detect.Calibrate(bin, cams, detect.Rings(rings), true) // cams[i].Homography set
```

A camera that can't be calibrated gets its reason in `Fit.Error`, worded for a person. With
`fitRings`, every camera must calibrate, or `Calibrate` returns the error.

Test it against the binary with `DARTCADE_VISION_BIN=$PWD/../target/release/dartcade-vision go test ./detect` in `go/`.
