# Station pages

The pages of `dartcade-vision-station`: the station (`station.html`: cameras, calibration, live
darts, labelling), the labeller (`label.html`, `dartcade-vision-station label DIR`) and the bench
report (`src/report`, `dartcade-vision-station report BENCH_OUT DIR`). Svelte 5, Vite, Tailwind and
TypeScript, with dartcade's colours and fonts.

The pages are built into `go/station/ui/` and embedded in the station with `go:embed`. The build
isn't committed: build the pages before the station, as CI does. A station built without them
serves a page saying so.

```sh
npm ci
npm run build      # writes ../go/station/ui/
npm run typecheck && npm run lint && npm test
```

## Working on the pages without a board

`--synthetic` serves the station with three made-up cameras. It starts uncalibrated, throws a dart
every few seconds and pulls them out after three. It logs where the 20 and the five points to click
by hand are in each camera's image.

```sh
# in go/
go run ./cmd/dartcade-vision-station --synthetic --listen localhost:8177 \
  --calibration /tmp/station/vision.json --record /tmp/station/dataset
```

It serves the pages it was built with. For live reloading, run `npm run dev` here as well and open
http://localhost:5173/station.html: Vite proxies the API to the station on port 8177
(`VISION_STATION` sets another).

To try the labeller, point `dartcade-vision-station label` at the recorded dataset (a copy, if the
station still writes to it):

```sh
go run ./cmd/dartcade-vision-station label --listen localhost:8178 /tmp/station/dataset
```
