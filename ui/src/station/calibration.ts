// Where each camera is in calibrating, as one value the page renders from.
import type { CamState, Point, Refusal } from '$lib/api'

// The clicks of a calibration by hand, in order (CalibrationPoints in calibration.go)
export const TARGETS = [
  'the outer double wire between 20 and 1',
  'the outer double wire between 6 and 10',
  'the outer double wire between 3 and 19',
  'the outer double wire between 11 and 14',
  "the bull's centre",
]

// What the page is doing with the cameras: nothing, a calibration by hand (its clicks so far),
// waiting for the click on the 20 (and why, when finding the board without one was refused),
// finding the board, or labelling the selected record's tip. Only one at a time.
export type Mode =
  | { kind: 'live' }
  | { kind: 'manual'; cam: number; clicks: Point[] }
  | { kind: 'twenty'; cam: number; because?: string }
  | { kind: 'finding'; cam: number }
  | { kind: 'labelling' }

// How a camera's last calibration attempt ended, when that's news the saved calibration doesn't show
export type Outcome = { kind: 'refused'; refusal: Refusal } | { kind: 'failed'; message: string }

export type Tone = 'bad' | 'warn' | 'good' | 'busy'

export interface CamStatus {
  tone: Tone
  title: string
  detail: string
}

export function camStatus(i: number, cam: CamState, mode: Mode, outcome: Outcome | undefined, autoWarnPx: number): CamStatus {
  if (mode.kind === 'manual' && mode.cam === i) {
    const n = mode.clicks.length
    return { tone: 'busy', title: `By hand: click ${n + 1} of ${TARGETS.length}`, detail: `Click ${TARGETS[n]}.` }
  }
  if (mode.kind === 'twenty' && mode.cam === i) {
    const click = "With the board empty, click the middle of the 20's single bed."
    return { tone: 'busy', title: 'Click the 20', detail: mode.because ? `${mode.because}. ${click}` : click }
  }
  if (mode.kind === 'finding' && mode.cam === i) {
    return { tone: 'busy', title: 'Finding the board…', detail: 'Fitting the wires to the edges in this frame. This takes a few seconds.' }
  }
  const kept = cam.calibrated ? 'The calibration it had is kept.' : 'It stays uncalibrated.'
  if (outcome?.kind === 'refused') {
    const r = outcome.refusal
    const fit = r.edges > 0 ? ` (${r.edges} edges, ${r.errorPx.toFixed(2)} px)` : ''
    return { tone: 'bad', title: 'Auto-calibration refused', detail: `${r.error}${fit}. ${kept}` }
  }
  if (outcome?.kind === 'failed') return { tone: 'bad', title: 'Calibration failed', detail: `${outcome.message}. ${kept}` }
  if (!cam.calibrated)
    return { tone: 'bad', title: 'Not calibrated', detail: 'Auto-calibrate on the empty board, or click five points by hand.' }
  const error = `${cam.errorPx.toFixed(2)} px · ${cam.errorMm.toFixed(1)} mm`
  if (cam.edges === 0) return { tone: 'good', title: 'Calibrated by hand', detail: error }
  if (cam.errorPx > autoWarnPx) {
    return {
      tone: 'warn',
      title: 'Loose fit',
      detail: `${error} on ${cam.edges} edges: check the rings sit on the wires and the 20 on the 20.`,
    }
  }
  if (cam.remembered) {
    return {
      tone: 'good',
      title: 'Calibrated again, the 20 kept',
      detail: `${error} on ${cam.edges} edges. Check the numbers drawn sit on the board's own; if not, click the 20.`,
    }
  }
  return { tone: 'good', title: 'Calibrated automatically', detail: `${error} on ${cam.edges} edges` }
}
