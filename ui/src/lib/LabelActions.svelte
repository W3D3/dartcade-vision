<script lang="ts">
  // What a person says a change was: a tip (clicked on the images), a typed segment, or a kind with
  // no tip. Each has a key (keys: listen for them on the page).
  import { DartRecord, labelText, normalSegment, post, type LabelKind } from './api'
  import { shortcuts } from './keys'

  let {
    record,
    onlabel,
    onerror,
    keys = false,
  }: {
    record: DartRecord
    onlabel: (r: DartRecord, kind: LabelKind | '') => void
    onerror: (message: string) => void
    keys?: boolean
  } = $props()

  let segment = $state('')
  let field = $state<HTMLInputElement | undefined>()
  let busy = $state(false)

  const MARKS: { kind: LabelKind | ''; text: string; key: string; title: string }[] = [
    { kind: 'miss', text: 'Miss', key: 'm', title: 'Off the board' },
    { kind: 'bounce', text: 'Bounce-out', key: 'o', title: 'Hit the board and fell out' },
    { kind: 'nodart', text: 'No dart', key: 'x', title: 'A hand, a shadow, the light' },
    { kind: 'takeout', text: 'Takeout', key: 't', title: 'Darts being pulled out' },
    { kind: '', text: 'Clear', key: 'c', title: 'Forget the label' },
  ]

  async function mark(kind: LabelKind | '') {
    busy = true
    const r = await post('/api/mark', DartRecord, { id: record.id, kind })
    busy = false
    if (r.ok) onlabel(r.value, kind)
    else onerror(r.error)
  }

  async function typed(e: SubmitEvent) {
    e.preventDefault()
    if (!segment.trim()) return
    busy = true
    const r = await post('/api/segment', DartRecord, { id: record.id, segment: normalSegment(segment) })
    busy = false
    if (r.ok) {
      segment = ''
      field?.blur()
      onlabel(r.value, 'segment')
    } else onerror(r.error)
  }

  const onkeydown = shortcuts(() =>
    keys
      ? {
          ...Object.fromEntries(MARKS.map(m => [m.key, () => void mark(m.kind)])),
          s: () => field?.focus(),
        }
      : {},
  )
</script>

<svelte:window {onkeydown} />

<div class="flex flex-col gap-3">
  <div class="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-sm">
    <span class="text-text-dim">Detector</span>
    <b class="font-display text-2xl">{record.detected?.segment ?? 'nothing'}</b>
    <span class="text-text-dim">Label</span>
    <b class="font-display text-2xl text-ice">{labelText(record.label) || '–'}</b>
  </div>
  <div class="flex flex-wrap gap-2">
    {#each MARKS as m (m.key)}
      <button class="btn" disabled={busy} title={m.title} onclick={() => mark(m.kind)}>
        {m.text}
        {#if keys}<span class="kbd">{m.key}</span>{/if}
      </button>
    {/each}
  </div>
  <form class="flex items-center gap-2" onsubmit={typed}>
    <label class="text-sm text-text-muted" for="segment">Segment</label>
    <input
      id="segment"
      bind:this={field}
      bind:value={segment}
      onkeydown={e => {
        if (e.key === 'Escape') field?.blur()
      }}
      class="h-9 w-24 rounded-lg border border-line-chip bg-surface-inset px-2 font-mono text-sm uppercase"
      placeholder="T20"
      autocomplete="off"
    />
    <button class="btn" disabled={busy || !segment.trim()}>Set</button>
    {#if keys}<span class="kbd">s</span>{/if}
  </form>
</div>
