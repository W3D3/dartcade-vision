<script lang="ts">
  // One camera: its live picture (or the selected dart's frame), the board drawn from its
  // calibration, and where it is in calibrating.
  import { Crosshair, Hand, LoaderCircle, Maximize2, Minimize2, Scan, Target } from '@lucide/svelte'
  import type { CamState, DartRecord, Point, Rings } from '$lib/api'
  import { COLOURS, cross, dartMarks, scaleFor, through, wires } from '$lib/board'
  import ZoomView from '$lib/ZoomView.svelte'
  import type { CamStatus, Mode } from './calibration'

  let {
    index,
    cam,
    rings,
    record,
    showing,
    mode,
    status,
    onpick,
    onauto,
    ontwenty,
    onmanual,
  }: {
    index: number
    cam: CamState
    rings: Rings
    // The dart whose marks show, and whether its frames show (else the live picture)
    record: DartRecord | null
    showing: boolean
    mode: Mode
    status: CamStatus
    onpick?: (p: Point) => void
    onauto: () => void
    ontwenty: () => void
    onmanual: () => void
  } = $props()

  let wide = $state(false)
  let live = $state<string | null>(null)

  // The live picture, a new frame every 0.7 s, swapped in once it has loaded so it never flickers
  $effect(() => {
    if (showing) return
    let stop = false
    const next = () => {
      const img = new Image()
      const src = `/cam/${index}?t=${Date.now()}`
      img.onload = () => {
        if (!stop) live = src
      }
      img.src = src
    }
    next()
    const timer = setInterval(next, 700)
    return () => {
      stop = true
      clearInterval(timer)
    }
  })

  const src = $derived(showing && record ? `/rec/${record.id}/after/${index}` : live)
  const busy = $derived(mode.kind !== 'live' && mode.kind !== 'labelling')
  const homography = $derived(showing && record ? record.homographies[index] : cam.homography)

  const TONES = {
    bad: 'border-danger-line bg-live-soft text-danger-text',
    warn: 'border-warn-line bg-warn-soft text-warn',
    good: 'border-accent-line bg-accent-tint text-accent',
    busy: 'border-warn-line bg-warn-soft text-warn',
  }

  function draw(g: CanvasRenderingContext2D, zoom: number) {
    const s = scaleFor(g.canvas.width, zoom)
    if (homography) {
      const to = through(homography)
      wires(g, to, rings, COLOURS.wire, s.mark, true)
      if (record) dartMarks(g, { detected: record.detected, labelTip: record.label?.tip, clicks: record.label?.clicks }, to, index, s)
    }
    if (mode.kind === 'manual' && mode.cam === index)
      for (const p of mode.clicks) cross(g, [p.X, p.Y], 9 * s.mark, COLOURS.pending, 2 * s.mark)
  }
</script>

<article class="card flex flex-col gap-2 p-3" class:col-span-full={wide}>
  <header class="flex items-center gap-2">
    <h3 class="font-display text-xl uppercase">Camera {index}</h3>
    <span class="min-w-0 flex-1 truncate text-xs text-text-dim" title={cam.name}>{cam.name}</span>
    <button class="btn btn-sm" title={wide ? 'Back to the grid' : 'Full width'} onclick={() => (wide = !wide)}>
      {#if wide}<Minimize2 size={14} />{:else}<Maximize2 size={14} />{/if}
    </button>
  </header>

  <ZoomView {src} alt="Camera {index}" width={cam.width} height={cam.height} {draw} {onpick}>
    {#if !cam.frame && !showing}
      <div class="absolute inset-0 grid place-items-center text-sm text-text-dim">No frame yet</div>
    {/if}
    {#if mode.kind === 'finding' && mode.cam === index}
      <div class="absolute inset-0 grid place-items-center bg-bg/60">
        <LoaderCircle class="animate-spin text-accent" size={40} />
      </div>
    {/if}
  </ZoomView>

  <div class="rounded-lg border px-3 py-2 text-sm {TONES[status.tone]}" role="status">
    <div class="flex items-center gap-2 font-semibold">
      {#if mode.kind === 'finding' && mode.cam === index}<LoaderCircle
          class="animate-spin"
          size={14}
        />{:else if status.tone === 'busy'}<Crosshair size={14} />{/if}
      {status.title}
    </div>
    <div class="text-xs opacity-90">{status.detail}</div>
  </div>

  <div class="flex flex-wrap items-center gap-2">
    <button
      class="btn"
      class:btn-primary={!cam.calibrated}
      disabled={busy}
      title={cam.calibrated
        ? 'Find the board again on the empty board, the 20 where this calibration has it: no click'
        : 'Click the 20 on the empty board: the rest is found'}
      onclick={onauto}><Scan size={16} /> Auto-calibrate</button
    >
    {#if cam.calibrated}
      <button class="btn" disabled={busy} title="Click the 20 on the empty board: the rest is found" onclick={ontwenty}
        ><Target size={16} /> Click the 20</button
      >
    {/if}
    <button class="btn" disabled={busy} title="Click four wires and the bull" onclick={onmanual}><Hand size={16} /> By hand</button>
    <span class="ml-auto text-right text-xs text-text-dim">
      {cam.width}×{cam.height}{cam.delayMs ? ` · ${cam.delayMs} ms behind` : ''}{cam.lock ? ` · ${cam.lock}` : ''}
    </span>
  </div>
</article>
