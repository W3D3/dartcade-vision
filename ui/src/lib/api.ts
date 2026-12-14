// The station's API (go/station: station.go, label.go), parsed where it comes in.
import * as z from 'zod/mini'

// A Go nil slice arrives as null
const list = <T extends z.core.$ZodType>(item: T) =>
  z.pipe(
    z.nullable(z.array(item)),
    z.transform(v => v ?? []),
  )

export const Point = z.object({ X: z.number(), Y: z.number() })
export type Point = z.infer<typeof Point>

// Board units (the outer double wire at radius 1, 20 up) to camera pixels, row-major 3×3
export const Homography = z.array(z.number())
export type Homography = z.infer<typeof Homography>

export const Rings = z.object({ bull50: z.number(), bull25: z.number(), single: z.number(), treble: z.number(), outer: z.number() })
export type Rings = z.infer<typeof Rings>

export const Sighting = z.object({ Cam: z.number(), Tip: Point, Pixel: Point })
export type Sighting = z.infer<typeof Sighting>

export const Confidence = z.enum(['sure', 'likely', 'unsure', ''])
export type Confidence = z.infer<typeof Confidence>

const Detection = z.object({
  tip: Point,
  segment: z.string(),
  sightings: list(Sighting),
  spreadMm: z._default(z.number(), 0),
  confidence: z._default(Confidence, ''),
})
export type Detection = z.infer<typeof Detection>

export const LabelKind = z.enum(['tip', 'segment', 'miss', 'bounce', 'nodart', 'takeout'])
export type LabelKind = z.infer<typeof LabelKind>

const Label = z.object({
  kind: LabelKind,
  tip: z.optional(Point),
  clicks: z.optional(z.array(z.object({ cam: z.number(), pixel: Point }))),
  segment: z.optional(z.string()),
})
export type Label = z.infer<typeof Label>

export const DartRecord = z.object({
  id: z.string(),
  at: z.string(),
  homographies: list(Homography),
  rings: z.optional(Rings),
  detected: z.nullable(Detection),
  label: z.optional(Label),
})
export type DartRecord = z.infer<typeof DartRecord>

const CamState = z.object({
  name: z.string(),
  width: z.number(),
  height: z.number(),
  lock: z.string(),
  frame: z.boolean(),
  delayMs: z.number(),
  calibrated: z.boolean(),
  homography: z.optional(Homography),
  errorPx: z.number(),
  errorMm: z.number(),
  edges: z.number(),
})
export type CamState = z.infer<typeof CamState>

const VisitDart = z.object({
  record: z.string(),
  segment: z.string(),
  score: z.number(),
  confidence: z.string(),
  spreadMm: z.number(),
  labelled: z.boolean(),
})
export type VisitDart = z.infer<typeof VisitDart>

// Something that reached into the board in the visit, after its first `after` darts
const VisitFlag = z.object({ why: z.enum(['hand', 'moved']), after: z.number() })
export type VisitFlag = z.infer<typeof VisitFlag>

export const TrackerStatus = z.enum(['uncalibrated', 'waiting', 'ready', 'visit', 'takeout'])
export type TrackerStatus = z.infer<typeof TrackerStatus>

export const StationState = z.object({
  cams: z.array(CamState),
  status: TrackerStatus,
  phase: z.string(),
  log: list(z.string()),
  error: z.string(),
  visit: list(VisitDart),
  flags: list(VisitFlag),
  stepMs: z.number(),
  gapMs: z.number(),
  records: list(DartRecord),
  total: z.number(),
  page: z.number(),
  pageSize: z.number(),
  latest: z.nullable(DartRecord),
  rings: Rings,
  selected: z.nullable(DartRecord),
  selectedPage: z.number(),
  autoWarnPx: z.number(),
})
export type StationState = z.infer<typeof StationState>

// What /api/calibrate and /api/autocalibrate answer when they refuse a fit (422)
const Refusal = z.object({ error: z.string(), edges: z.number(), errorPx: z.number() })
export type Refusal = z.infer<typeof Refusal>

export type Result<T> = { ok: true; value: T } | { ok: false; status: number; error: string; body?: unknown }

async function call<T>(path: string, schema: z.ZodMiniType<T>, init?: RequestInit): Promise<Result<T>> {
  let res: Response
  try {
    res = await fetch(path, init)
  } catch (e) {
    return { ok: false, status: 0, error: `the station doesn't answer (${String(e)})` }
  }
  if (!res.ok) {
    const text = (await res.text()).trim()
    let body: unknown
    try {
      body = JSON.parse(text)
    } catch {
      body = undefined
    }
    // The Go side's errors start with their package's name
    return { ok: false, status: res.status, error: (text || res.statusText).replace(/^vision: /, ''), body }
  }
  if (res.status === 204) return { ok: true, value: schema.parse(undefined) }
  return { ok: true, value: schema.parse(await res.json()) }
}

export const get = <T>(path: string, schema: z.ZodMiniType<T>) => call(path, schema)

export const post = <T>(path: string, schema: z.ZodMiniType<T>, body?: unknown) =>
  call(path, schema, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })

export const Anything = z.unknown()

// The refusal's details, when a failed calibration says what it found
export function refusalOf(r: Result<unknown>): Refusal | null {
  if (r.ok || r.status !== 422) return null
  const parsed = Refusal.safeParse(r.body)
  return parsed.success ? { ...parsed.data, error: parsed.data.error.replace(/^vision: /, '') } : null
}

export function labelText(l: Label | undefined): string {
  if (!l) return ''
  switch (l.kind) {
    case 'tip':
    case 'segment':
      return l.segment ?? ''
    case 'miss':
      return 'miss'
    case 'bounce':
      return 'bounce-out'
    case 'takeout':
      return 'takeout'
    case 'nodart':
      return 'no dart'
  }
}

// A typed segment as the API takes it: T20, D5, S1, 25, Bull
export const normalSegment = (s: string) =>
  s
    .trim()
    .toUpperCase()
    .replace(/^BULL$/, 'Bull')
