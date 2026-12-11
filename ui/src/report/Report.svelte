<script lang="ts">
  // The bench's page of the darts the detector got wrong (`dartcade-vision-station report`), opened
  // from disk: its data is in window.REPORT, written by WriteReport in report.go.
  import * as z from 'zod/mini'
  import { Homography, Point, Rings, Sighting } from '$lib/api'
  import { COLOURS, dartMarks, scaleFor, through, wires } from '$lib/board'
  import BoardView from '$lib/BoardView.svelte'
  import BrandMark from '$lib/BrandMark.svelte'
  import { shortcuts } from '$lib/keys'
  import { toggleMarks } from '$lib/marks.svelte'
  import ZoomView from '$lib/ZoomView.svelte'

  const Wrong = z.object({
    id: z.string(),
    label: z.string(),
    segment: z.string(),
    verdict: z.string(),
    found: z.boolean(),
    labelTip: z.nullable(Point),
    tip: z.nullable(Point),
    sightings: z.nullable(z.array(Sighting)),
    homographies: z.array(Homography),
    rings: Rings,
    board: z.string(),
    frames: z.array(z.string()),
  })
  const Data = z.object({ summary: z.string(), total: z.number(), wrong: z.nullable(z.array(Wrong)) })

  const data = Data.parse(Reflect.get(window, 'REPORT'))
  const wrong = data.wrong ?? []
  let sel = $state(0)
  const rec = $derived(wrong.at(sel))
  const marks = $derived(
    rec && {
      detected: rec.tip
        ? { tip: rec.tip, segment: rec.segment, sightings: rec.sightings ?? [], spreadMm: 0, confidence: '' as const }
        : null,
      labelTip: rec.labelTip ?? undefined,
    },
  )

  const onkeydown = shortcuts(() => ({
    j: () => (sel = Math.min(wrong.length - 1, sel + 1)),
    k: () => (sel = Math.max(0, sel - 1)),
    ArrowDown: () => (sel = Math.min(wrong.length - 1, sel + 1)),
    ArrowUp: () => (sel = Math.max(0, sel - 1)),
    h: toggleMarks,
  }))
</script>

<svelte:window {onkeydown} />

<header class="flex flex-wrap items-center gap-3 border-b border-line px-4 py-2">
  <BrandMark size={26} />
  <h1 class="font-display text-2xl uppercase">Vision bench</h1>
  <span class="text-sm text-text-muted">{wrong.length} of {data.total} darts wrong</span>
  <span class="ml-auto flex flex-wrap gap-3 text-xs text-text-dim">
    <span style:color={COLOURS.label}>✚ label</span>
    <span style:color={COLOURS.detector}>✚ detector</span>
    <span style:color={COLOURS.sighting}>● each camera's tip</span>
    <span><span class="kbd">j</span>/<span class="kbd">k</span> next / previous · <span class="kbd">h</span> hide marks · wheel zooms</span>
  </span>
</header>
<details class="border-b border-line px-4 py-2">
  <summary class="cursor-pointer text-sm text-text-muted">Summary</summary>
  <pre class="mt-2 overflow-x-auto font-mono text-xs text-text-dim">{data.summary}</pre>
</details>

<main class="grid gap-4 p-4 md:grid-cols-[300px_minmax(0,1fr)]">
  <ol class="card max-h-64 self-start overflow-auto md:sticky md:top-4 md:max-h-[calc(100dvh-2rem)]">
    {#each wrong as r, i (r.id)}
      <li>
        <button
          class="block w-full cursor-pointer border-b border-line px-3 py-2 text-left hover:bg-surface-hover"
          class:bg-surface-inset={i === sel}
          class:shadow-[inset_3px_0_var(--color-ice)]={i === sel}
          onclick={() => (sel = i)}
        >
          <b class="font-display text-lg text-ice">{r.label}</b> → <b class="font-display text-lg">{r.found ? r.segment : 'none'}</b>
          <span class="block text-xs text-text-dim">{r.id} · {r.verdict}</span>
        </button>
      </li>
    {:else}
      <li class="p-3 text-sm text-text-dim">The detector got every dart right.</li>
    {/each}
  </ol>
  {#if rec && marks}
    <section class="flex min-w-0 flex-col gap-3">
      <h2 class="font-mono text-sm">{rec.id}: {rec.verdict}</h2>
      <div class="grid gap-3 xl:grid-cols-2">
        <div class="card p-3"><BoardView src={rec.board} rings={rec.rings} dart={marks} /></div>
        {#each rec.frames as src, cam (src)}
          <div class="card p-3">
            <div class="mb-1 text-xs text-text-dim">Camera {cam}, after</div>
            <ZoomView
              {src}
              alt="Camera {cam}"
              draw={(g: CanvasRenderingContext2D, zoom: number) => {
                const s = scaleFor(g.canvas.width, zoom)
                const to = through(rec.homographies[cam])
                wires(g, to, rec.rings, COLOURS.wire, s.line)
                dartMarks(g, marks, to, cam, s)
              }}
            />
          </div>
        {/each}
      </div>
    </section>
  {/if}
</main>
