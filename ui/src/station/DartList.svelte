<script lang="ts">
  // The recorded changes, newest first, a page at a time: what the detector said and the label.
  import { ChevronLeft, ChevronRight } from '@lucide/svelte'
  import { labelText, type DartRecord } from '$lib/api'
  import { CONFIDENCE_COLOURS, distanceMm } from '$lib/board'

  let {
    records,
    total,
    page,
    pageSize,
    dartsOnly = $bindable(),
    selected,
    onselect,
    onpage,
  }: {
    records: DartRecord[]
    total: number
    page: number
    pageSize: number
    dartsOnly: boolean
    selected: string | null
    onselect: (id: string) => void
    onpage: (page: number) => void
  } = $props()

  const pages = $derived(Math.max(1, Math.ceil(total / pageSize)))
  const time = (at: string) => new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
</script>

<section class="card flex flex-col">
  <header class="flex flex-wrap items-center gap-2 border-b border-line p-3">
    <h2 class="font-display text-xl uppercase">Darts</h2>
    <span class="text-xs text-text-dim">{total} {dartsOnly ? 'with a dart' : 'changes'}</span>
    <label class="ml-auto flex items-center gap-2 text-xs text-text-muted">
      <input type="checkbox" bind:checked={dartsOnly} class="accent-accent" /> only darts
    </label>
  </header>
  {#if records.length === 0}
    <p class="p-4 text-sm text-text-dim">Nothing recorded yet. Every change the tracker sees shows here.</p>
  {:else}
    <ol>
      {#each records as r (r.id)}
        {@const d = r.detected}
        {@const off = d && r.label?.tip ? distanceMm(d.tip, r.label.tip) : null}
        <li>
          <button
            class="grid w-full cursor-pointer grid-cols-[4.5rem_minmax(0,1fr)_minmax(0,1fr)] items-baseline gap-2 border-b border-line px-3 py-2 text-left hover:bg-surface-hover"
            class:bg-surface-inset={selected === r.id}
            class:shadow-[inset_3px_0_var(--color-ice)]={selected === r.id}
            onclick={() => onselect(r.id)}
          >
            <span class="font-mono text-xs text-text-dim">{time(r.at)}</span>
            <span class="truncate">
              {#if d}
                <b class="font-display text-xl">{d.segment}</b>
                {#if d.confidence}<span class="text-xs" style:color={CONFIDENCE_COLOURS[d.confidence]}>{d.confidence}</span>{/if}
                <span class="text-xs text-text-dim">cam {d.sightings.map(s => s.Cam).join(',')}</span>
              {:else}<span class="text-sm text-text-dim">no dart found</span>{/if}
            </span>
            <span class="truncate">
              {#if r.label}
                <b class="font-display text-xl text-ice">{labelText(r.label)}</b>
                {#if r.label.kind === 'segment'}<span class="text-xs text-text-dim">segment only</span>{/if}
                {#if off !== null}<span class="text-xs text-text-dim">{off.toFixed(1)} mm off</span>{/if}
              {:else}<span class="text-xs text-text-dim">unlabelled</span>{/if}
            </span>
          </button>
        </li>
      {/each}
    </ol>
  {/if}
  <footer class="flex items-center gap-2 p-3">
    <button class="btn btn-sm" disabled={page === 0} onclick={() => onpage(page - 1)}><ChevronLeft size={14} /> Newer</button>
    <span class="flex-1 text-center text-xs text-text-dim">page {page + 1} of {pages}</span>
    <button class="btn btn-sm" disabled={page + 1 >= pages} onclick={() => onpage(page + 1)}>Older <ChevronRight size={14} /></button>
  </footer>
</section>
