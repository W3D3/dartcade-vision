// The board's geometry and the marks drawn over an image of it. Board units: the outer double wire
// at radius 1, 20 straight up (board.go).
import type { Detection, Homography, Point, Rings } from './api'

// The regulation sizes, for records made before boards were measured (StandardRings in board.go)
export const STANDARD_RINGS: Rings = { bull50: 0.037, bull25: 0.094, single: 0.582, treble: 0.629, outer: 0.953 }

export const radii = (r: Rings = STANDARD_RINGS) => [r.bull50, r.bull25, r.single, r.treble, r.outer, 1]

// Clockwise from the top
export const NUMBERS = [20, 1, 18, 4, 13, 6, 10, 15, 2, 17, 3, 19, 7, 16, 8, 11, 14, 9, 12, 5]

export const MM_PER_UNIT = 170

export type ToImage = (x: number, y: number) => [number, number]

export function through(h: Homography): ToImage {
  return (x, y) => {
    const w = h[6] * x + h[7] * y + h[8]
    return [(h[0] * x + h[1] * y + h[2]) / w, (h[3] * x + h[4] * y + h[5]) / w]
  }
}

// The board view's frame (BoardView in boardview.go): radius 1 at a third of its width
export const boardViewTo =
  (size: number): ToImage =>
  (x, y) => [size / 2 + (x * size) / 3, size / 2 - (y * size) / 3]

export const boardViewFrom = (size: number, p: Point): Point => ({ X: ((p.X - size / 2) * 3) / size, Y: ((size / 2 - p.Y) * 3) / size })

export const COLOURS = {
  wire: 'rgba(198, 242, 78, 0.6)', // the lime accent
  wireFaint: 'rgba(239, 238, 230, 0.28)',
  number: 'rgba(239, 238, 230, 0.7)',
  detector: '#e6cf7a',
  label: '#9ec8ff',
  sighting: '#ff5a4f',
  pending: '#e6cf7a',
} as const

export const CONFIDENCE_COLOURS: Record<string, string> = { sure: '#c6f24e', likely: '#e6cf7a', unsure: '#ff5a4f' }

// How big a mark is: thin lines at any zoom, markers that grow slower than the picture as it zooms in
export interface Scale {
  line: number
  mark: number
}

export function scaleFor(imageWidth: number, zoom: number, reference = 640): Scale {
  const unit = imageWidth / reference
  return { line: unit / zoom, mark: unit / Math.sqrt(zoom) }
}

export function wires(g: CanvasRenderingContext2D, to: ToImage, rings: Rings | undefined, colour: string, lw: number, numbers = false) {
  const r = radii(rings)
  g.strokeStyle = colour
  g.lineWidth = lw
  for (const rad of r) {
    g.beginPath()
    for (let k = 0; k <= 160; k++) {
      const a = (k / 160) * 2 * Math.PI
      const [x, y] = to(rad * Math.cos(a), rad * Math.sin(a))
      if (k) g.lineTo(x, y)
      else g.moveTo(x, y)
    }
    g.stroke()
  }
  for (let k = 0; k < 20; k++) {
    const a = Math.PI / 2 - Math.PI / 20 - (k * Math.PI) / 10
    const [x1, y1] = to(r[1] * Math.cos(a), r[1] * Math.sin(a))
    const [x2, y2] = to(Math.cos(a), Math.sin(a))
    g.beginPath()
    g.moveTo(x1, y1)
    g.lineTo(x2, y2)
    g.stroke()
  }
  if (!numbers) return
  g.fillStyle = COLOURS.number
  g.font = `600 ${20 * lw}px 'Instrument Sans', system-ui`
  g.textAlign = 'center'
  g.textBaseline = 'middle'
  NUMBERS.forEach((n, k) => {
    const a = Math.PI / 2 - (k * Math.PI) / 10
    const [x, y] = to(1.12 * Math.cos(a), 1.12 * Math.sin(a))
    g.fillText(String(n), x, y)
  })
}

export function cross(g: CanvasRenderingContext2D, [x, y]: [number, number], r: number, colour: string, lw: number) {
  g.strokeStyle = colour
  g.lineWidth = lw
  g.beginPath()
  g.moveTo(x - r, y)
  g.lineTo(x + r, y)
  g.moveTo(x, y - r)
  g.lineTo(x, y + r)
  g.stroke()
}

export function dot(g: CanvasRenderingContext2D, [x, y]: [number, number], r: number, colour: string) {
  g.fillStyle = colour
  g.beginPath()
  g.arc(x, y, r, 0, 2 * Math.PI)
  g.fill()
}

// The detected tip's confidence circle: every camera's tip lies within it, and a sure dart's stays
// clear of the wires (Assess in board.go: max(3 mm, spread))
export function spread(g: CanvasRenderingContext2D, d: Detection, to: ToImage, lw: number) {
  const r = Math.max(3, d.spreadMm) / MM_PER_UNIT
  g.strokeStyle = CONFIDENCE_COLOURS[d.confidence] ?? COLOURS.detector
  g.lineWidth = lw
  g.beginPath()
  for (let k = 0; k <= 48; k++) {
    const a = (k / 48) * 2 * Math.PI
    const [x, y] = to(d.tip.X + r * Math.cos(a), d.tip.Y + r * Math.sin(a))
    if (k) g.lineTo(x, y)
    else g.moveTo(x, y)
  }
  g.stroke()
}

// The marks of one dart over one image: the detector's tip and spread, each camera's sighting, the
// label's tip and clicks. cam: whose image (null: the board view, which shows every sighting).
export interface DartMarks {
  detected?: Detection | null
  labelTip?: Point
  clicks?: { cam: number; pixel: Point }[]
}

export function dartMarks(g: CanvasRenderingContext2D, d: DartMarks, to: ToImage, cam: number | null, s: Scale) {
  for (const sg of d.detected?.sightings ?? []) {
    if (cam === null) dot(g, to(sg.Tip.X, sg.Tip.Y), 4 * s.mark, COLOURS.sighting)
    else if (sg.Cam === cam) dot(g, [sg.Pixel.X, sg.Pixel.Y], 5 * s.mark, COLOURS.sighting)
  }
  if (d.detected) {
    spread(g, d.detected, to, 1.5 * s.mark)
    cross(g, to(d.detected.tip.X, d.detected.tip.Y), 10 * s.mark, COLOURS.detector, 2 * s.mark)
  }
  for (const c of d.clicks ?? []) if (c.cam === cam) dot(g, [c.pixel.X, c.pixel.Y], 4 * s.mark, COLOURS.label)
  if (d.labelTip) cross(g, to(d.labelTip.X, d.labelTip.Y), 10 * s.mark, COLOURS.label, 2 * s.mark)
}

export const distanceMm = (a: Point, b: Point) => Math.hypot(a.X - b.X, a.Y - b.Y) * MM_PER_UNIT
