<script lang="ts">
  // The visit as the tracker scored it (a person's label wins), three throws and the total.
  import type { VisitDart } from '$lib/api'
  import { CONFIDENCE_COLOURS } from '$lib/board'

  let {
    visit,
    selected,
    big = false,
    onselect,
  }: { visit: VisitDart[]; selected: string | null; big?: boolean; onselect?: (id: string) => void } = $props()

  const total = $derived(visit.reduce((sum, d) => sum + d.score, 0))
</script>

<section class="grid grid-cols-[repeat(3,minmax(0,1fr))_minmax(0,0.8fr)] gap-3">
  {#each [0, 1, 2] as i (i)}
    {@const d = visit.at(i)}
    <button
      class="card flex flex-col items-center justify-center px-2 py-3 text-center transition-colors enabled:cursor-pointer enabled:hover:bg-surface-hover"
      class:border-accent={i === visit.length - 1}
      class:outline-2={d && d.record === selected}
      class:outline-ice={d && d.record === selected}
      disabled={!d || !onselect}
      onclick={() => d && onselect?.(d.record)}
    >
      <span class="font-display leading-none {big ? 'text-[16vw]' : 'text-6xl lg:text-7xl'}" class:text-text-dim={!d}
        >{d?.segment ?? '–'}</span
      >
      <span class="mt-1 text-text-muted {big ? 'text-[2.5vw]' : 'text-sm'}">
        {#if d}
          {d.score} ·
          {#if d.labelled}<span class="text-ice">labelled</span>
          {:else if d.segment === '?'}<span class="text-warn">click its tip</span>
          {:else if d.confidence}<span style:color={CONFIDENCE_COLOURS[d.confidence]}>{d.confidence}</span> ±{Math.round(d.spreadMm)} mm
          {/if}
        {:else}&nbsp;{/if}
      </span>
    </button>
  {/each}
  <div class="flex flex-col items-center justify-center text-center">
    <span class="font-display leading-none text-accent {big ? 'text-[13vw]' : 'text-6xl lg:text-7xl'}">{visit.length ? total : ''}</span>
    <span class="mt-1 text-text-muted {big ? 'text-[2.5vw]' : 'text-sm'}">{visit.length ? 'visit' : ''}</span>
  </div>
</section>
