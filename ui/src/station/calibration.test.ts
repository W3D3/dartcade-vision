import { describe, expect, it } from 'vitest'
import type { CamState } from '$lib/api'
import { camStatus, type Mode, type Outcome } from './calibration'

const cam = (over: Partial<CamState> = {}): CamState => ({
  name: 'cam',
  width: 1280,
  height: 720,
  lock: '',
  frame: true,
  delayMs: 0,
  calibrated: true,
  errorPx: 0.8,
  errorMm: 0.4,
  edges: 300,
  remembered: false,
  ...over,
})
const live: Mode = { kind: 'live' }

describe('camStatus', () => {
  it('says an uncalibrated camera needs calibrating', () => {
    expect(camStatus(0, cam({ calibrated: false }), live, undefined, 1)).toMatchObject({ tone: 'bad', title: 'Not calibrated' })
  })

  it('gives a fit with its px and mm error, and how it was made', () => {
    expect(camStatus(0, cam(), live, undefined, 1)).toEqual({
      tone: 'good',
      title: 'Calibrated automatically',
      detail: '0.80 px · 0.4 mm on 300 edges',
    })
    expect(camStatus(0, cam({ edges: 0, errorPx: 1.5 }), live, undefined, 1)).toMatchObject({ tone: 'good', title: 'Calibrated by hand' })
  })

  it('asks to check the numbers on a calibration found again with no click', () => {
    expect(camStatus(0, cam({ remembered: true }), live, undefined, 1)).toEqual({
      tone: 'good',
      title: 'Calibrated again, the 20 kept',
      detail: "0.80 px · 0.4 mm on 300 edges. Check the numbers drawn sit on the board's own; if not, click the 20.",
    })
    expect(camStatus(0, cam({ remembered: true, errorPx: 1.4 }), live, undefined, 1)).toMatchObject({ tone: 'warn', title: 'Loose fit' })
  })

  it('says why the 20 must be clicked when finding it without a click was refused', () => {
    expect(camStatus(0, cam(), { kind: 'twenty', cam: 0, because: 'the board looks turned' }, undefined, 1)).toEqual({
      tone: 'busy',
      title: 'Click the 20',
      detail: "the board looks turned. With the board empty, click the middle of the 20's single bed.",
    })
    expect(camStatus(0, cam(), { kind: 'twenty', cam: 0 }, undefined, 1).detail).toBe("With the board empty, click the middle of the 20's single bed.")
  })

  it('warns about a loose automatic fit', () => {
    expect(camStatus(0, cam({ errorPx: 1.4 }), live, undefined, 1)).toMatchObject({ tone: 'warn', title: 'Loose fit' })
  })

  it('shows a refusal with its reason and that the old calibration stays', () => {
    const s = camStatus(0, cam(), live, { kind: 'refused', refusal: { error: 'click the 20', edges: 40, errorPx: 3.21 } }, 1)
    expect(s.tone).toBe('bad')
    expect(s.detail).toBe('click the 20 (40 edges, 3.21 px). The calibration it had is kept.')
  })

  it('walks through the clicks by hand on that camera only', () => {
    const mode: Mode = { kind: 'manual', cam: 1, clicks: [{ X: 1, Y: 2 }] }
    expect(camStatus(1, cam(), mode, undefined, 1)).toMatchObject({ tone: 'busy', title: 'By hand: click 2 of 5' })
    expect(camStatus(0, cam(), mode, undefined, 1).title).toBe('Calibrated automatically')
  })

  it('is busy while the board is being found, over an earlier refusal', () => {
    const refused: Outcome = { kind: 'refused', refusal: { error: 'x', edges: 0, errorPx: 0 } }
    expect(camStatus(0, cam(), { kind: 'finding', cam: 0 }, refused, 1)).toMatchObject({ tone: 'busy', title: 'Finding the board…' })
  })
})
