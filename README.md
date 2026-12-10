# dartcade-bridge

Dart detection for dartcade: from each camera's frames and its calibration to where a dart landed
and the segment it scored.

## The detector

`dartcade_vision` is a Rust library on OpenCV. Build a `Board` from each camera's calibration
(a board-to-image homography and its frame size) and the board's rings. Then, for each dart, call
`Board::detect` with every camera's gray frame of the empty board at the visit's start, of the
board before the dart, and of the board after it. It returns:

- `Outcome::Dart(Throw)`, with the tip in board units (bull at the origin, y up, r = 1 at the outer
  double wire), the `Segment` as dartcade scores it (`backend/src/shared/board.ts`), and how many
  cameras agree on it. A dart past the board (in the surround) is a miss: segment `M<n>`, 0 points.
- `Outcome::Bounce` when the board changed but no camera saw a dart land.
- `Outcome::Nothing`.

It also returns each camera's own read, for debug views.

## The bridge's side

dartcade's bridge stays in Go and keeps its own frames and motion tracking. It runs the detector as
a child process:

- `src/bin/dartcade-vision.rs` is that process. The bridge sends the calibration once, then three
  boards' frames per dart, and gets one JSON line back. The protocol is versioned and described at
  the top of the file.
- `go/detect` is the bridge's Go client for it, with no cgo. Its README says how to wire it in.

## Building

`nix develop` gives a shell with Rust, OpenCV and libclang. In it, `cargo build --release` and
`cargo test` work against the system OpenCV.

`scripts/with-static-opencv.sh <cargo command>` builds the OpenCV modules the detector uses as
static libraries and runs the command against them, so the result needs no OpenCV installed. Pass
`--no-default-features`, because the bench's image loading isn't part of that build. It runs
natively on Linux, macOS and Windows. CI builds `dartcade-vision` this way for the bridge's
targets (linux and darwin on amd64 and arm64, windows on amd64), tests each binary through the Go
client on a runner without OpenCV, and attaches them to a release on a `v*` tag.

## Benchmark

```
cargo run --release --bin bench -- DATASET OUT [--go-junit GO_JUNIT] [--repeat N]
```

This scores the detector on a labelled dartcade vision dataset. It scores darts labelled by tip or segment, misses, and
changes labelled as no dart or a bounce-out (right when no dart is reported). It prints the tallies
and writes a
JUnit report (`OUT/junit.xml`, one test per dart) plus per-camera details (`OUT/darts.tsv`). With
`--go-junit` it also lists the darts where it and the Go detector disagree. The dataset holds
private camera images, so keep it and the report out of git.
