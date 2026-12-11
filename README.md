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

The Go code is one module, `github.com/W3D3/dartcade-vision/go`, with no cgo, so the bridge keeps
building with `CGO_ENABLED=0`. `go/detect` is the client for `dartcade-vision`. Its
[README](go/detect/README.md) says how to wire it in.

- `detect.Start` runs `dartcade-vision` with the board's calibration. `Detector.Locate` then scores
  each dart from three boards per camera: the empty board at the visit's start, the board before
  the dart, and the board after it. The answer is a dart (its tip, its segment, and whether all,
  some or one camera agree), a bounce, or nothing.
- `detect.Calibrate` runs `dartcade-vision calibrate` once. Each camera sends its frame of the
  empty board with a click on the 20's bed, five clicks by hand, or a calibration to refine. With
  `fitRings`, the board's rings are measured from every camera and each camera is fitted to them.

The protocol is versioned and documented at the top of
[`src/bin/dartcade-vision.rs`](src/bin/dartcade-vision.rs).

## The station

`dartcade-vision-station` is how the datasets are recorded, labelled and calibrated for. It runs on
the machine the board's cameras are plugged into, a Raspberry Pi for example, and serves a page to
open from a laptop or a tablet:

- **Cameras.** Every camera through ffmpeg, its exposure and white balance locked once they settle
  (on Linux), and how far behind its frames arrive.
- **Calibration.** Each camera from a click on the 20, or from five clicks by hand, and Fit board to
  measure the rings. `dartcade-vision calibrate` does the work.
- **Tracking.** The tracker (`go/vision`) watches for motion, waits for the board to settle, and
  asks `dartcade-vision` where each new dart landed. It tells a takeout from a dart, and the page
  shows the visit as it is scored.
- **A dataset.** With `--record DIR`, every change the tracker sees is kept: each camera's frames
  before and after, the clip of the impact, the calibration, and what was detected. A person labels
  each one on the page, live or later with `dartcade-vision-station label DIR`. The benchmark reads
  these datasets.

It needs the cameras to itself: nothing else may hold them while it runs.

### Running it on the Pi

Build the pages and the station for the Pi, and fetch the Pi's `dartcade-vision` from a release:

```sh
(cd ui && npm ci && npm run build)
(cd go && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o ../dist/dartcade-vision-station ./cmd/dartcade-vision-station)
gh release download -R W3D3/dartcade-vision -p dartcade-vision-linux-arm64 -O dist/dartcade-vision
chmod +x dist/dartcade-vision
scp dist/dartcade-vision-station dist/dartcade-vision pi:
```

On the Pi, with ffmpeg installed and nothing else using the cameras:

```sh
./dartcade-vision-station --list                      # the cameras
./dartcade-vision-station --listen :8077 --record ~/vision-dataset
```

Open `http://<pi>:8077`. The station finds `dartcade-vision` next to itself (`--detector` gives
another). The calibration is kept where the bridge keeps its config: `$DARTCADE_CONFIG_DIR/vision.json`,
else `~/.config/dartcade/vision.json` (`--calibration` gives another). If the Pi falls behind, try
`--fps 15`.

To work on the page without a board, `--synthetic` serves three made-up cameras: see
[ui/README.md](ui/README.md).

## Code

| Path | What it holds |
|---|---|
| `src/calibrate/` | The board found from one click (`auto.rs`), the fit to the board's edges and the ring measurement (`refine.rs`), the ellipse of the board's outer circle (`conic.rs`), and homography fitting (`plane.rs`). Plain Rust, no OpenCV. |
| `src/detect.rs` | One camera: the change between frames, the dart's line, and its tip. |
| `src/election.rs` | The cameras combined into one tip. |
| `src/scoring.rs` | The segment under a point. |
| `src/bin/dartcade-vision.rs` | The bridge's child process. |
| `src/bin/bench.rs` | The benchmark. |
| `go/detect/` | The Go client for `dartcade-vision`. |
| `go/vision/` | The cameras (ffmpeg capture and the camera controls), the tracker and its events, the board's segments, the calibration file, and synthetic cameras for tests. |
| `go/station/` | The station: its page's API, the dataset, and the labeller. |
| `go/cmd/dartcade-vision-station/` | The station's command. |
| `ui/` | The station's pages: Svelte 5, Vite, Tailwind and TypeScript. They build into `go/station/ui/`, embedded in the station. |

## Building

`nix develop` gives a shell with Rust, OpenCV, libclang, Go, Node and ffmpeg. In it,
`cargo build --release` and `cargo test --release` work against the system OpenCV.

The station's pages build with `npm ci && npm run build` in `ui/`. Then, in `go/`,
`DARTCADE_VISION_BIN=$PWD/../target/release/dartcade-vision go test ./...` tests the Go module
against the binary. Without `DARTCADE_VISION_BIN`, the tests that need the binary are skipped.

`scripts/with-static-opencv.sh <cargo command>` builds the OpenCV modules the detector uses as
static libraries, then runs the cargo command against them, so the result needs no OpenCV
installed. It runs natively on Linux, macOS and Windows. On a Mac, `ARCH=amd64` or `ARCH=arm64`
builds for that architecture.

## Continuous integration

On every push and pull request, CI builds `dartcade-vision` this way for each of the bridge's
platforms. It runs the tests, then tests each binary through the Go client on a runner without
OpenCV. The calibration is tested on synthetic boards. A `v*` tag attaches the binaries to a
release as `dartcade-vision-<os>-<arch>`.

A `station` job builds and checks the pages, then runs `go vet` and `go test -race` over the Go
module with the pages embedded, against the Linux binary. It also builds the station for each
platform, attached to a `v*` tag's release as `dartcade-vision-station-<os>-<arch>`.

To release, tag the same commit twice: `vX.Y.Z` for the binaries and `go/vX.Y.Z` for the Go module,
which lives in `go/`. The release also carries `SHA256SUMS` for every binary. The bridge pins
the version and those sums, and checks each binary against them before it ships it.

## Benchmark

```
cargo run --release --bin bench -- DATASET OUT [--calibrate] [--min-right PCT] [--against JUNIT]
```

This scores the detector on a labelled dataset recorded by the station. Each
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

It prints the tallies and writes a JUnit report (`OUT/junit.xml`, one test per dart), each
camera's reads (`OUT/darts.tsv`) and the wrong darts (`OUT/report.json`). With the pages built,
`dartcade-vision-station report OUT DIR` (in `go/`) turns those into `DIR/index.html`, a page of each
wrong dart's board view and frames, with the label's tip, the detector's and each camera's; open it
from disk. CI puts the page for the recorded calibration in the `bench` artifact, at `recorded/page`.

CI runs it twice on every push, with the recorded calibration and with one made anew, and fails
below 84 %. The tallies go in the run's summary. On a pull request it compares both runs with the
base's and keeps one comment on the pull request up to date with the result.

A new version of the dataset goes up as a new release (`dataset-2`, and so on), and `DATASET` in
`.github/workflows/ci.yml` names the one CI uses. The bench only needs each record's
`record.json`, `before-*.png` and `after-*.png`: the labelled records, the empty boards their visits
start from, and the first empty board of each calibration.
