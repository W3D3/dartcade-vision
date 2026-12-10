# detect

The bridge's Go client for `dartcade-vision`. It is plain Go with no cgo, so the bridge still
builds with `CGO_ENABLED=0`. Only `dartcade-vision` contains OpenCV, linked in statically.

To use it in dartcade:

1. Copy this directory to `bridge/internal/detect` and drop its `go.mod`.
2. Ship the `dartcade-vision` binary next to the bridge. CI builds `dartcade-vision-<os>-<arch>` for
   the bridge's targets, and a `v*` tag attaches them to a release.
3. Start one detector per board. Pass each camera's `vision.Homography` (board to image), its
   frame size, and the board's `vision.Rings`:

   ```go
   det, err := detect.Start(bin, cams, detect.Rings(rings))
   ```

4. Where `vision.Tracker` calls `Detector.Locate(before, after, empty)`, call
   `det.Locate(empty, before, after)` instead. Note the argument order. `empty` may be nil.

`Result.Result` is `dart` (with `Tip`, `Segment` and `Agreement` set), `bounce` or `none`.
`Segment` has the backend's `Segment` shape. `Result.Cameras` holds each camera's read, for the
debug views.

Test it against the binary with `DARTCADE_VISION_BIN=$PWD/../../target/release/dartcade-vision go test`.
