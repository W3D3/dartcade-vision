# Vision pages

The pages of `bridge vision`: the station (`station.html`, cameras, calibration, live darts,
labelling), the labeller (`label.html`, `bridge vision label DIR`) and the bench report
(`src/report`, `bridge vision bench --report DIR`). Svelte 5, Vite, Tailwind and TypeScript, as in
`backend/frontend`, with its colours and fonts.

The pages are built into `bridge/internal/vision/ui/` and embedded in the bridge with
`go:embed`. The build isn't committed: build the pages before the bridge, as CI, the release and
the bridge's Dockerfile do. A bridge built without them serves a page saying so.

```sh
npm ci
npm run build      # writes ../internal/vision/ui/
npm run typecheck && npm run lint && npm test
```

## Working on the pages without a board

A synthetic station serves the page with three made-up cameras. It starts uncalibrated, throws a
dart every few seconds and pulls them out after three. Its calibration and the darts it records go
to `VISION_SERVE_DIR` (default: a temporary directory).

```sh
# in bridge/
VISION_SERVE=localhost:8177 go test ./internal/vision -run TestServeSynthStation -count=1 -timeout 0 -v
```

It serves the pages it was built with. For live reloading, run `npm run dev` here as well and open
http://localhost:5173/station.html: Vite proxies the API to the station on port 8177
(`VISION_STATION` sets another). The test log prints where the 20 and the five points to click by
hand are in each camera's image.

To try the labeller, point `bridge vision label` at the recorded dataset (a copy, if the station
still writes to it):

```sh
go run ./cmd/bridge vision label --listen localhost:8178 "$VISION_SERVE_DIR/dataset"
```
