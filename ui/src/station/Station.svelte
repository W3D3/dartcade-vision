<script lang="ts">
  // The vision page (`dartcade-vision-station`): the cameras and their calibration, what the tracker scores,
  // and labelling what it got wrong. ?screen: the board's own monitor, status and scoreboard only.
  import { CircleAlert, Crosshair, Eye, EyeOff, LoaderCircle, RotateCcw, Target, X } from '@lucide/svelte'
  import { Anything, DartRecord, get, post, refusalOf, Rings, StationState, type Point } from '$lib/api'
  import { MM_PER_UNIT } from '$lib/board'
  import BoardView from '$lib/BoardView.svelte'
  import BrandMark from '$lib/BrandMark.svelte'
  import { shortcuts } from '$lib/keys'
  import LabelActions from '$lib/LabelActions.svelte'
  import { marks, toggleMarks } from '$lib/marks.svelte'
  import CameraCard from './CameraCard.svelte'
  import { camStatus, TARGETS, type Mode, type Outcome } from './calibration'
  import DartList from './DartList.svelte'
  import Scoreboard from './Scoreboard.svelte'

  const SCREEN = new URLSearchParams(location.search).has('screen')

  let station = $state<StationState | null>(null)
  let unreachable = $state(false)
  let page = $state(0)
  let dartsOnly = $state(false)
  // The record the page looks at: cameras and board view show it as it landed; null: live and the newest
  let selected = $state<string | null>(null)
  let jump = false // turn the list to the selected record's page on the next refresh
  let mode = $state<Mode>({ kind: 'live' })
  let outcomes = $state<Record<number, Outcome | undefined>>({})
  let fitting = $state(false)
  let notice: { tone: 'good' | 'bad'; text: string } | null = $state(null)

  let noticeTimer: ReturnType<typeof setTimeout> | undefined
  function tell(tone: 'good' | 'bad', text: string) {
    notice = { tone, text }
    clearTimeout(noticeTimer)
    noticeTimer = setTimeout(() => (notice = null), tone === 'good' ? 6000 : 12000)
  }

  let inFlight = false
  async function refresh() {
    if (inFlight) return
    inFlight = true
    const q = `page=${page}${dartsOnly ? '&darts=1' : ''}${selected ? `&select=${encodeURIComponent(selected)}` : ''}`
    const r = await get(`/api/state?${q}`, StationState)
    inFlight = false
    unreachable = !r.ok
    if (!r.ok) return
    if (jump) {
      jump = false
      if (r.value.selectedPage >= 0 && r.value.selectedPage !== page) {
        page = r.value.selectedPage
        return refresh()
      }
    }
    station = r.value
  }

  $effect(() => {
    void refresh()
    const timer = setInterval(() => void refresh(), 500)
    return () => clearInterval(timer)
  })

  function select(id: string | null, labelling = false) {
    selected = id
    mode = labelling ? { kind: 'labelling' } : { kind: 'live' }
    jump = true
    void refresh()
  }

  // Calibrating works on the live picture, never a selected dart's frames
  function startCalibration(next: Mode & { cam: number }) {
    selected = null
    outcomes[next.cam] = undefined
    mode = next
  }

  async function pick(cam: number, p: Point) {
    if (mode.kind === 'manual' && mode.cam === cam) {
      const clicks = [...mode.clicks, p]
      if (clicks.length < TARGETS.length) {
        mode = { ...mode, clicks }
        return
      }
      mode = { kind: 'finding', cam }
      const r = await post('/api/calibrate', Anything, { cam, clicks })
      if (!r.ok) outcomes[cam] = { kind: 'failed', message: r.error }
    } else if (mode.kind === 'twenty' && mode.cam === cam) {
      mode = { kind: 'finding', cam }
      const r = await post('/api/autocalibrate', Anything, { cam, twenty: p })
      const refusal = refusalOf(r)
      if (refusal) outcomes[cam] = { kind: 'refused', refusal }
      else if (!r.ok) outcomes[cam] = { kind: 'failed', message: r.error }
    } else if (mode.kind === 'labelling' && selected) {
      const r = await post('/api/click', DartRecord, { id: selected, cam, pixel: p })
      if (!r.ok) tell('bad', r.error)
      await refresh()
      return // stays labelling: click more cameras
    }
    mode = { kind: 'live' }
    await refresh()
  }

  async function fitBoard() {
    fitting = true
    const r = await post('/api/fit-board', Rings)
    fitting = false
    if (r.ok) {
      const mm = (u: number) => (u * MM_PER_UNIT).toFixed(1)
      tell(
        'good',
        `Board fitted: treble ${mm(r.value.single)}–${mm(r.value.treble)} mm, double ${mm(r.value.outer)}–170 mm. Each camera's fit is on its card.`,
      )
    } else tell('bad', `Fitting the board refused: ${r.error}`)
    await refresh()
  }

  async function reset() {
    const r = await post('/api/reset', Anything)
    if (!r.ok) tell('bad', r.error)
    await refresh()
  }

  async function missed() {
    const r = await post('/api/missed', DartRecord)
    if (!r.ok) {
      tell('bad', r.error)
      return
    }
    select(r.value.id, true) // label it: click its tip on the board view or a camera
  }

  async function boardPick(tip: Point) {
    if (!boardRecord) return
    const r = await post('/api/board-click', DartRecord, { id: boardRecord.id, tip })
    if (!r.ok) tell('bad', r.error)
    await refresh()
  }

  function escape() {
    if (mode.kind === 'finding') return
    if (mode.kind !== 'live') mode = { kind: 'live' }
    else selected = null
  }

  const onkeydown = shortcuts(() => ({ Escape: escape, h: toggleMarks }))

  // The record the board view and the marks show: the selected one, else the newest
  const boardRecord = $derived(station?.selected ?? station?.latest ?? null)
  const selectedRecord = $derived(selected ? (station?.selected ?? null) : null)

  const prompt = $derived.by(() => {
    if (mode.kind === 'manual')
      return `Camera ${mode.cam}: click ${TARGETS[mode.clicks.length]} (${mode.clicks.length + 1} of ${TARGETS.length})`
    if (mode.kind === 'twenty') return `Camera ${mode.cam}: with the board empty, click the middle of the 20's single bed`
    if (mode.kind === 'finding') return `Camera ${mode.cam}: finding the board…`
    if (mode.kind === 'labelling') return 'Click the real tip on one or more cameras, or on the board view'
    if (selectedRecord) return `Looking at the dart from ${new Date(selectedRecord.at).toLocaleTimeString()} as it landed`
    return null
  })

  const DETECTOR = {
    rust: { text: 'Rust detector (dartcade-vision)', class: 'bg-[#b7410e] text-white' },
    go: { text: 'Go detector', class: 'bg-surface-chip text-text-muted' },
  }

  const STATUS = {
    uncalibrated: 'bg-live text-bg',
    waiting: 'bg-surface-chip text-text',
    ready: 'bg-accent text-accent-fg',
    visit: 'bg-accent text-accent-fg',
    takeout: 'bg-warn text-bg',
  }
</script>

<svelte:window {onkeydown} />

{#if !station}
  <main class="grid h-dvh place-items-center text-text-dim">
    {#if unreachable}<span
        ><CircleAlert class="mr-2 inline text-live" size={18} />The station doesn't answer. Is <code>dartcade-vision-station</code> running?</span
      >
    {:else}<LoaderCircle class="animate-spin" />{/if}
  </main>
{:else if SCREEN}
  <main class="flex h-dvh flex-col gap-[2vw] p-[2vw]">
    <div class="rounded-card px-4 py-[1vw] text-center font-display text-[6vw] leading-none uppercase {STATUS[station.status]}">
      {station.phase}
    </div>
    <Scoreboard visit={station.visit} selected={null} big />
    <span
      class="fixed right-3 bottom-3 rounded-chip px-3 py-1 font-mono text-[2vw] font-semibold {DETECTOR[
        station.detector === 'rust' ? 'rust' : 'go'
      ].class}"
    >
      {DETECTOR[station.detector === 'rust' ? 'rust' : 'go'].text}
    </span>
  </main>
{:else}
  <div class="sticky top-0 z-20">
    <header class="flex flex-wrap items-center gap-2 border-b border-line bg-bg/95 px-4 py-2 backdrop-blur">
      <BrandMark size={26} />
      <h1 class="mr-2 font-display text-2xl uppercase">Vision <span class="text-sm text-text-dim normal-case">prototype</span></h1>
      <span
        class="rounded-chip px-2 py-0.5 font-mono text-xs font-semibold {DETECTOR[station.detector === 'rust' ? 'rust' : 'go'].class}"
        title="Which detector locates the darts"
      >
        {DETECTOR[station.detector === 'rust' ? 'rust' : 'go'].text}
      </span>
      <span
        class="text-xs {station.gapMs > 50 ? 'text-warn' : 'text-text-dim'}"
        title="How often a shot is taken, and how long one takes to process"
      >
        a shot every {Math.round(station.gapMs)} ms · processing {Math.round(station.stepMs)} ms
      </span>
      <div class="ml-auto flex flex-wrap gap-2">
        <button class="btn" title="Forget the board: the next still view is the empty board" onclick={reset}
          ><RotateCcw size={16} /> Reset</button
        >
        <button
          class="btn"
          disabled={fitting || !station.cams.every(c => c.calibrated)}
          title="With the board empty: measure its rings and fit every camera to them (needs every camera calibrated)"
          onclick={fitBoard}
        >
          {#if fitting}<LoaderCircle class="animate-spin" size={16} /> Fitting…{:else}<Target size={16} /> Fit board{/if}
        </button>
        <button class="btn" title="A dart landed that it didn't see: add it and click its tip" onclick={missed}
          ><Crosshair size={16} /> Missed a dart</button
        >
        <button class="btn" title="Hide the marks drawn over the images (h)" onclick={toggleMarks}>
          {#if marks.hidden}<Eye size={16} /> Show marks{:else}<EyeOff size={16} /> Hide marks{/if}
          <span class="kbd">h</span>
        </button>
      </div>
    </header>
    {#if prompt}
      <div class="flex items-center gap-3 border-t border-warn-line bg-warn-soft px-4 py-2 text-warn" data-prompt>
        <span class="flex-1 font-semibold">{prompt}</span>
        {#if mode.kind !== 'finding'}
          <button class="btn btn-sm" onclick={escape}
            >{mode.kind === 'live' ? 'Back to live' : mode.kind === 'labelling' ? 'Done' : 'Cancel'} <span class="kbd">Esc</span></button
          >
        {/if}
      </div>
    {/if}
  </div>

  {#if unreachable || station.error || notice || fitting}
    <div class="flex flex-col gap-2 px-4 pt-3">
      {#if unreachable}<p class="rounded-lg border border-danger-line bg-live-soft px-3 py-2 text-sm text-danger-text">
          The station stopped answering. Showing what it said last.
        </p>{/if}
      {#if station.error}<p class="rounded-lg border border-danger-line bg-live-soft px-3 py-2 text-sm text-danger-text">
          {station.error}
        </p>{/if}
      {#if fitting}
        <p class="flex items-center gap-2 rounded-lg border border-warn-line bg-warn-soft px-3 py-2 text-sm text-warn">
          <LoaderCircle class="animate-spin" size={16} /> Fitting the board: keep it empty and still for a few seconds…
        </p>
      {/if}
      {#if notice}
        <p
          class="flex items-start gap-2 rounded-lg border px-3 py-2 text-sm {notice.tone === 'good'
            ? 'border-accent-line bg-accent-tint text-accent'
            : 'border-danger-line bg-live-soft text-danger-text'}"
        >
          <span class="flex-1">{notice.text}</span>
          <button class="cursor-pointer" title="Dismiss" onclick={() => (notice = null)}><X size={16} /></button>
        </p>
      {/if}
    </div>
  {/if}

  <div class="flex flex-col gap-3 p-4">
    <div class="rounded-card px-4 py-2 text-center font-display text-3xl uppercase md:text-5xl {STATUS[station.status]}">
      {station.phase}
    </div>
    <Scoreboard visit={station.visit} {selected} onselect={(id: string) => select(id)} />
  </div>

  <main class="grid gap-4 px-4 pb-6 lg:grid-cols-[minmax(0,1fr)_400px]">
    <section class="grid content-start gap-3 sm:grid-cols-[repeat(auto-fit,minmax(300px,1fr))]">
      {#each station.cams as cam, i (i)}
        <CameraCard
          index={i}
          {cam}
          rings={station.rings}
          record={boardRecord}
          showing={selected !== null}
          {mode}
          status={camStatus(i, cam, mode, outcomes[i], station.autoWarnPx)}
          onpick={(mode.kind === 'manual' || mode.kind === 'twenty') && mode.cam === i
            ? (p: Point) => pick(i, p)
            : mode.kind === 'labelling'
              ? (p: Point) => pick(i, p)
              : undefined}
          onauto={() => startCalibration({ kind: 'twenty', cam: i })}
          onmanual={() => startCalibration({ kind: 'manual', cam: i, clicks: [] })}
        />
      {/each}
      <details class="card col-span-full p-3" open>
        <summary class="cursor-pointer font-display text-xl uppercase">Notes</summary>
        <pre class="mt-2 max-h-56 overflow-auto font-mono text-xs whitespace-pre-wrap text-text-dim">{station.log
            .map((_, i, log) => log[log.length - 1 - i])
            .join('\n')}</pre>
      </details>
    </section>

    <aside class="flex flex-col gap-4">
      <section class="card p-3">
        <h2 class="mb-2 font-display text-xl uppercase">
          Board view <span class="font-sans text-xs text-text-dim normal-case"
            >{boardRecord ? (selected ? 'the selected dart' : 'the newest change') : 'no dart yet'}</span
          >
        </h2>
        <BoardView
          src={boardRecord ? `/rec/${boardRecord.id}/board` : null}
          rings={boardRecord?.rings}
          dart={boardRecord ? { detected: boardRecord.detected, labelTip: boardRecord.label?.tip } : undefined}
          onpick={boardRecord ? boardPick : undefined}
        />
      </section>

      {#if selectedRecord}
        <section class="card flex flex-col gap-3 p-3">
          <h2 class="font-display text-xl uppercase">
            This dart <span class="font-mono text-xs text-text-dim normal-case">{selectedRecord.id}</span>
          </h2>
          <button
            class="btn"
            class:btn-primary={mode.kind !== 'labelling'}
            onclick={() => (mode = mode.kind === 'labelling' ? { kind: 'live' } : { kind: 'labelling' })}
          >
            <Crosshair size={16} />
            {mode.kind === 'labelling' ? 'Done clicking' : 'Click its tip'}
          </button>
          <LabelActions record={selectedRecord} keys onlabel={() => void refresh()} onerror={(e: string) => tell('bad', e)} />
        </section>
      {/if}

      <DartList
        records={station.records}
        total={station.total}
        {page}
        pageSize={station.pageSize}
        bind:dartsOnly={
          () => dartsOnly,
          (v: boolean) => {
            dartsOnly = v
            page = 0
            void refresh()
          }
        }
        {selected}
        onselect={(id: string) => select(id)}
        onpage={(p: number) => {
          page = p
          void refresh()
        }}
      />
    </aside>
  </main>
{/if}
