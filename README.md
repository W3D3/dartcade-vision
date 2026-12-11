<p align="center">
  <img src="docs/logo.svg" alt="dartcade-vision logo" width="96" height="96">
</p>

<h1 align="center">dartcade-vision</h1>

<p align="center">
  <strong>Cameras in, darts out: the eyes of dartcade's bridge.</strong>
</p>

<p align="center">
  <a href="https://github.com/W3D3/dartcade-vision/actions/workflows/ci.yml"><img src="https://github.com/W3D3/dartcade-vision/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
</p>

---

dartcade-vision finds the board in each camera's view and scores every dart that lands on it. It
is a Rust library on OpenCV and a small binary, `dartcade-vision`. dartcade's bridge, written in
Go, runs that binary as a child process. The bridge keeps the cameras, the frames and the motion
tracking. dartcade-vision does the image work:

- **Calibration.** It finds the board from one click on the 20, fits each camera to hundreds of
  the board's own edges, and measures the board's ring wires. Boards differ from the regulation
  sizes by a few millimetres, enough to score a dart beside a wire in the wrong bed.
- **Detection.** From each camera's frames before and after a dart, it finds the tip, combines
  the cameras into one point on the board, and scores it as dartcade does: `T20`, `25`, or `M20`
  for a miss beside the 20. When the board changes but no dart landed, as with a bounce-out, it
  says so.

It runs on the bridge's platforms: Linux and macOS on amd64 and arm64, and Windows on amd64.
OpenCV is linked in, so the binary needs nothing installed next to it. On a desktop CPU, a dart
seen by three cameras takes about 5 ms, and calibrating three cameras with the rings about 2.5 s.

## Board units

Points on the board are in board units. The bull is at the origin, y points up, and r = 1 is the
outer double wire, 170 mm out. A calibration is one homography per camera, from board units to
image pixels, with pixel centres at +0.5. The board's rings are radii in the same units:

| Name | Wire | Regulation |
|---|---|---|
| `bull50` | inner bull | 0.037 |
| `bull25` | outer bull | 0.094 |
| `single` | inner single to treble | 0.582 |
| `treble` | treble to outer single | 0.629 |
| `outer` | outer single to double | 0.953 |

## Using it from the bridge

`go/detect` is the bridge's Go client. It has no cgo, so the bridge keeps building with
`CGO_ENABLED=0`. Its [README](go/detect/README.md) says how to wire it in.

- `detect.Start` runs `dartcade-vision` with the board's calibration. `Detector.Locate` then scores
  each dart from three boards per camera: the empty board at the visit's start, the board before
  the dart, and the board after it. The answer is a dart (its tip, its segment, and whether all,
  some or one camera agree), a bounce, or nothing.
- `detect.Calibrate` runs `dartcade-vision calibrate` once. Each camera sends its frame of the
  empty board with a click on the 20's bed, five clicks by hand, or a calibration to refine. With
  `fitRings`, the board's rings are measured from every camera and each camera is fitted to them.

The protocol is versioned and documented at the top of
[`src/bin/dartcade-vision.rs`](src/bin/dartcade-vision.rs).

## Code

| Path | What it holds |
|---|---|
| `src/calibrate/` | The board found from one click (`auto.rs`), the fit to the board's edges and the ring measurement (`refine.rs`), the ellipse of the board's outer circle (`conic.rs`), and homography fitting (`plane.rs`). Plain Rust, no OpenCV. |
| `src/detect.rs` | One camera: the change between frames, the dart's line, and its tip. |
| `src/election.rs` | The cameras combined into one tip. |
| `src/scoring.rs` | The segment under a point. |
| `src/bin/dartcade-vision.rs` | The bridge's child process. |
| `src/bin/bench.rs` | The benchmark. |
| `go/detect/` | The bridge's Go client. |

## Building

`nix develop` gives a shell with Rust, OpenCV, libclang and Go. In it, `cargo build --release`
and `cargo test --release` work against the system OpenCV.

`scripts/with-static-opencv.sh <cargo command>` builds the OpenCV modules the detector uses as
static libraries, then runs the cargo command against them, so the result needs no OpenCV
installed. It runs natively on Linux, macOS and Windows. On a Mac, `ARCH=amd64` or `ARCH=arm64`
builds for that architecture.

## Continuous integration

On every push and pull request, CI builds `dartcade-vision` this way for each of the bridge's
platforms. It runs the tests, then tests each binary through the Go client on a runner without
OpenCV. The calibration is tested on synthetic boards. A `v*` tag attaches the binaries to a
release as `dartcade-vision-<os>-<arch>`.

## Benchmark

```
cargo run --release --bin bench -- DATASET OUT [--calibrate] [--min-right PCT] [--against JUNIT]
```

This scores the detector on a labelled dataset recorded by the bridge's vision station. Each
record is a directory holding `record.json` (the calibration it was recorded with, its place in
the visit, and a label) and every camera's 8-bit gray PNG frames before and after the change. The
dataset is published as a release asset:

```
gh release download dataset-1 -R W3D3/dartcade-vision -p vision-dataset.tar -O - | tar -x
cargo run --release --bin bench -- vision-dataset bench-out
```

- A label is a dart placed by its tip or by its segment, a miss, no dart, or a bounce-out. No dart
  and a bounce-out count as right when no dart is reported. Any miss matches any other miss, since
  every miss scores 0.
- `--calibrate` calibrates every camera anew for each calibration in the dataset. It starts from
  that calibration's first empty board and a click where it puts the 20, then measures the rings.
  It prints how far the new calibration lands from the recorded one, then scores the darts with it.
- `--min-right PCT` exits with an error when fewer than PCT % of the labelled changes are right.
- `--against JUNIT` compares with an earlier run's report, in `OUT/against.md`: both scores, the
  darts that fail now but were right then, and the ones fixed.

It prints the tallies and writes a JUnit report (`OUT/junit.xml`, one test per dart) and each
camera's reads (`OUT/darts.tsv`).

CI runs it twice on every push, with the recorded calibration and with one made anew, and fails
below 84 %. The tallies go in the run's summary. On a pull request it compares both runs with the
base's and keeps one comment on the pull request up to date with the result.

A new version of the dataset goes up as a new release (`dataset-2`, and so on), and `DATASET` in
`.github/workflows/ci.yml` names the one CI uses. The bench only needs each record's
`record.json`, `before-*.png` and `after-*.png`: the labelled records, the empty boards their visits
start from, and the first empty board of each calibration.
