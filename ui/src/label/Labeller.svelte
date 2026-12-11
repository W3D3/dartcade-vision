<script lang="ts">
  // The labelling page (`dartcade-vision-station label DIR`): go through a recorded dataset at a desk and say
  // where each dart really is, mostly from the keyboard.
  import { CircleAlert, Keyboard, LoaderCircle, Maximize2, Minimize2, X } from '@lucide/svelte'
  import * as z from 'zod/mini'
  import { DartRecord, get, labelText, post, type LabelKind, type Point } from '$lib/api'
  import { COLOURS, dartMarks, scaleFor, through, wires } from '$lib/board'
  import BoardView from '$lib/BoardView.svelte'
  import BrandMark from '$lib/BrandMark.svelte'
  import { shortcuts } from '$lib/keys'
  import LabelActions from '$lib/LabelActions.svelte'
  import { toggleMarks } from '$lib/marks.svelte'
  import ZoomView from '$lib/ZoomView.svelte'

  let records = $state<DartRecord[] | null>(null)
  let failed = $state<string | null>(null)
  let sel = $state(0)
  let phase = $state<'after' | 'before'>('after')
  let unlabelledOnly = $state(false)
  let help = $state(false)
  let error = $state<string | null>(null)
  let list = $state<HTMLOListElement | undefined>()
  let wide = $state<number | null>(null)

  $effect(() => {
    void get('/api/records', z.array(DartRecord)).then(r => {
      if (!r.ok) {
        failed = r.error
        return
      }
      records = r.value
      const first = r.value.findIndex(x => !x.label)
      sel = Math.max(0, first)
    })
  })

  const record = $derived(records?.[sel])
  const done = $derived(records?.filter(r => r.label).length ?? 0)
  const visible = $derived(records?.map((r, i) => ({ r, i })).filter(({ r, i }) => !unlabelledOnly || !r.label || i === sel) ?? [])

  $effect(() => {
    const _sel = sel
    list?.querySelector('[aria-current="true"]')?.scrollIntoView({ block: 'nearest' })
  })

  function select(i: number) {
    if (records && i >= 0 && i < records.length) sel = i
  }

  function nextUnlabelled(dir: 1 | -1) {
    if (!records) return
    for (let i = sel + dir; i >= 0 && i < records.length; i += dir) {
      if (!records[i].label) {
        sel = i
        return
      }
    }
  }

  function update(r: DartRecord) {
    if (records) records[records.findIndex(x => x.id === r.id)] = r
  }

  async function click(path: string, body: object) {
    const r = await post(path, DartRecord, body)
    if (r.ok) update(r.value)
    else error = r.error
  }

  const onkeydown = shortcuts(() => ({
    ArrowRight: () => select(sel + 1),
    ArrowLeft: () => select(sel - 1),
    n: () => nextUnlabelled(1),
    p: () => nextUnlabelled(-1),
    b: () => (phase = phase === 'after' ? 'before' : 'after'),
    h: toggleMarks,
    '?': () => (help = !help),
    Escape: () => (help = false),
  }))

  const KEYS: [string, string][] = [
    ['click', 'the tip, on the board view or one or more cameras'],
    ['s', 'type a segment (Enter sets it)'],
    ['m', 'miss: off the board'],
    ['o', 'bounce-out'],
    ['x', 'no dart: a hand, a shadow'],
    ['t', 'takeout'],
    ['c', 'clear the label'],
    ['n / p', 'next / previous unlabelled'],
    ['← / →', 'previous / next'],
    ['b', 'before / after frames'],
    ['h', 'hide the marks'],
    ['wheel, pinch', 'zoom; drag to move'],
  ]
</script>

<svelte:window {onkeydown} />

{#if !records}
  <main class="grid h-dvh place-items-center text-text-dim">
    {#if failed}<span><CircleAlert class="mr-2 inline text-live" size={18} />{failed}</span>{:else}<LoaderCircle
        class="animate-spin"
      />{/if}
  </main>
{:else}
  <header class="sticky top-0 z-20 flex flex-wrap items-center gap-3 border-b border-line bg-bg/95 px-4 py-2 backdrop-blur">
    <BrandMark size={26} />
    <h1 class="font-display text-2xl uppercase">Label darts</h1>
    <div class="flex min-w-48 flex-1 items-center gap-2 text-sm">
      <div class="h-2 max-w-64 flex-1 overflow-hidden rounded-full bg-surface-inset">
        <div class="h-full bg-accent" style:width="{records.length ? (done / records.length) * 100 : 0}%"></div>
      </div>
      <span class="text-text-muted">{done} of {records.length} labelled</span>
    </div>
    <label class="flex items-center gap-2 text-sm text-text-muted">
      <input type="checkbox" bind:checked={unlabelledOnly} class="accent-accent" /> unlabelled only
    </label>
    <button class="btn" onclick={() => (help = !help)}><Keyboard size={16} /> Keys <span class="kbd">?</span></button>
  </header>

  {#if error}
    <p class="mx-4 mt-3 flex items-center gap-2 rounded-lg border border-danger-line bg-live-soft px-3 py-2 text-sm text-danger-text">
      <span class="flex-1">{error}</span><button class="cursor-pointer" title="Dismiss" onclick={() => (error = null)}
        ><X size={16} /></button
      >
    </p>
  {/if}

  {#if help}
    <div class="fixed inset-0 z-30 grid place-items-center bg-bg/70 p-4" role="presentation" onclick={() => (help = false)}>
      <div class="card w-full max-w-md p-4" role="dialog" aria-label="Keyboard shortcuts">
        <h2 class="mb-3 font-display text-2xl uppercase">Keys</h2>
        <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
          {#each KEYS as [k, what] (k)}
            <dt><span class="kbd">{k}</span></dt>
            <dd class="text-text-muted">{what}</dd>
          {/each}
        </dl>
      </div>
    </div>
  {/if}

  <main class="grid gap-4 p-4 md:grid-cols-[200px_minmax(0,1fr)] lg:grid-cols-[260px_minmax(0,1fr)]">
    <ol bind:this={list} class="card max-h-64 overflow-auto md:sticky md:top-16 md:max-h-[calc(100dvh-5rem)]">
      {#each visible as { r, i } (r.id)}
        <li>
          <button
            class="flex w-full cursor-pointer items-baseline gap-2 border-b border-line px-3 py-1.5 text-left text-sm hover:bg-surface-hover"
            class:bg-surface-inset={i === sel}
            class:shadow-[inset_3px_0_var(--color-ice)]={i === sel}
            aria-current={i === sel}
            onclick={() => select(i)}
          >
            <span class="font-mono text-xs text-text-dim">{r.id.slice(9)}</span>
            <span class="flex-1 truncate">{r.detected?.segment ?? '–'}</span>
            <b class="text-ice">{labelText(r.label)}</b>
          </button>
        </li>
      {:else}
        <li class="p-3 text-sm text-text-dim">Every record is labelled.</li>
      {/each}
    </ol>

    {#if record}
      <section class="flex min-w-0 flex-col gap-4">
        <div class="grid gap-4 xl:grid-cols-[minmax(0,560px)_minmax(0,1fr)]">
          <div class="card p-3">
            <BoardView
              src="/rec/{record.id}/board"
              rings={record.rings}
              dart={{ detected: record.detected, labelTip: record.label?.tip }}
              onpick={(tip: Point) => click('/api/board-click', { id: record.id, tip })}
            />
          </div>
          <div class="card flex flex-col gap-4 p-3">
            <div class="flex flex-wrap items-baseline gap-2">
              <h2 class="font-mono text-sm">{record.id}</h2>
              <span class="text-xs text-text-dim">{sel + 1} of {records.length}</span>
              <div class="ml-auto flex gap-1">
                {#each ['before', 'after'] as const as p (p)}
                  <button class="btn btn-sm" class:btn-primary={phase === p} onclick={() => (phase = p)}>{p}</button>
                {/each}
                <span class="kbd self-center">b</span>
              </div>
            </div>
            <LabelActions
              {record}
              keys
              onlabel={(r: DartRecord, kind: LabelKind | '') => {
                update(r)
                if (kind) nextUnlabelled(1)
              }}
              onerror={(e: string) => (error = e)}
            />
            <p class="text-xs text-text-dim">
              Click the tip on the board view or on the cameras. <span class="kbd">?</span> shows every key.
            </p>
          </div>
        </div>
        <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {#each record.homographies as h, i (i)}
            <div class="card p-2" class:col-span-full={wide === i}>
              <div class="mb-1 flex items-center justify-between text-xs text-text-dim">
                Camera {i}, {phase}
                <button
                  class="btn btn-sm"
                  title={wide === i ? 'Back to the grid' : 'Full width'}
                  onclick={() => (wide = wide === i ? null : i)}
                >
                  {#if wide === i}<Minimize2 size={14} />{:else}<Maximize2 size={14} />{/if}
                </button>
              </div>
              <ZoomView
                src="/rec/{record.id}/{phase}/{i}"
                alt="Camera {i}"
                draw={(g: CanvasRenderingContext2D, zoom: number) => {
                  const s = scaleFor(g.canvas.width, zoom)
                  const to = through(h)
                  wires(g, to, record.rings, COLOURS.wire, s.line)
                  dartMarks(g, { detected: record.detected, labelTip: record.label?.tip, clicks: record.label?.clicks }, to, i, s)
                }}
                onpick={(pixel: Point) => click('/api/click', { id: record.id, cam: i, pixel })}
              />
            </div>
          {/each}
        </div>
      </section>
    {:else}
      <p class="text-text-dim">No records in this dataset.</p>
    {/if}
  </main>
{/if}
