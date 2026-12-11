<script lang="ts">
  // An image with marks drawn over it that zooms in place: the wheel or a pinch zooms (1–8×) around
  // the pointer, a drag pans, and a tap that didn't move picks the image pixel under it. Zoomed, the
  // same pointer movement crosses far fewer of the image's pixels, so a tip is easy to hit.
  import type { Snippet } from 'svelte'
  import type { Point } from './api'

  let {
    src,
    alt,
    width = 0,
    height = 0,
    draw,
    onpick,
    children,
  }: {
    src: string | null
    alt: string
    // The image's size before it loads, so the layout doesn't jump
    width?: number
    height?: number
    draw?: (g: CanvasRenderingContext2D, zoom: number) => void
    onpick?: (p: Point) => void
    children?: Snippet
  } = $props()

  let view = $state<HTMLDivElement | undefined>()
  let canvas = $state<HTMLCanvasElement | undefined>()
  let img = $state<HTMLImageElement | undefined>()
  let natural = $state({ w: 0, h: 0 })
  let s = $state(1)
  let tx = $state(0)
  let ty = $state(0)

  const size = $derived(natural.w ? natural : { w: width, h: height })

  $effect(() => {
    const g = canvas?.getContext('2d')
    if (!g || !canvas || !size.w) return
    if (canvas.width !== size.w) canvas.width = size.w
    if (canvas.height !== size.h) canvas.height = size.h
    g.clearRect(0, 0, size.w, size.h)
    draw?.(g, s)
  })

  // Keeps the zoomed image covering the view
  function clamp() {
    if (!view) return
    const w = view.clientWidth
    const h = view.clientHeight
    tx = Math.min(0, Math.max(w - w * s, tx))
    ty = Math.min(0, Math.max(h - h * s, ty))
  }

  // Zooms to next keeping the point (cx, cy) of the view where it is
  function zoomAt(next: number, cx: number, cy: number) {
    next = Math.min(8, Math.max(1, next))
    tx = cx - ((cx - tx) * next) / s
    ty = cy - ((cy - ty) * next) / s
    s = next
    clamp()
  }

  const local = (e: { clientX: number; clientY: number }) => {
    const r = view?.getBoundingClientRect()
    return r ? { x: e.clientX - r.left, y: e.clientY - r.top } : { x: 0, y: 0 }
  }

  function onwheel(e: WheelEvent) {
    e.preventDefault()
    const { x, y } = local(e)
    zoomAt(s * (e.deltaY < 0 ? 1.25 : 0.8), x, y)
  }

  // The pointers down on the view, and where the gesture started
  // eslint-disable-next-line svelte/prefer-svelte-reactivity -- the gesture's bookkeeping, never rendered
  const pointers = new Map<number, { x: number; y: number }>()
  let gesture: { x: number; y: number; tx: number; ty: number; s: number; dist: number; moved: boolean } | null = null

  function start() {
    const ps = [...pointers.values()]
    const cx = ps.reduce((a, p) => a + p.x, 0) / ps.length
    const cy = ps.reduce((a, p) => a + p.y, 0) / ps.length
    const dist = ps.length > 1 ? Math.hypot(ps[0].x - ps[1].x, ps[0].y - ps[1].y) : 0
    gesture = { x: cx, y: cy, tx, ty, s, dist, moved: gesture?.moved ?? false }
  }

  function onpointerdown(e: PointerEvent) {
    if (e.button !== 0) return
    view?.setPointerCapture(e.pointerId)
    pointers.set(e.pointerId, local(e))
    start()
    if (pointers.size > 1 && gesture) gesture.moved = true // a pinch is never a pick
  }

  function onpointermove(e: PointerEvent) {
    if (!pointers.has(e.pointerId) || !gesture) return
    pointers.set(e.pointerId, local(e))
    const ps = [...pointers.values()]
    const cx = ps.reduce((a, p) => a + p.x, 0) / ps.length
    const cy = ps.reduce((a, p) => a + p.y, 0) / ps.length
    if (Math.abs(cx - gesture.x) + Math.abs(cy - gesture.y) > 4) gesture.moved = true
    if (!gesture.moved) return
    s = gesture.s
    tx = gesture.tx + cx - gesture.x
    ty = gesture.ty + cy - gesture.y
    if (ps.length > 1 && gesture.dist > 0) zoomAt((gesture.s * Math.hypot(ps[0].x - ps[1].x, ps[0].y - ps[1].y)) / gesture.dist, cx, cy)
    else clamp()
  }

  function onpointerup(e: PointerEvent) {
    if (!pointers.delete(e.pointerId)) return
    const picked = gesture && !gesture.moved && pointers.size === 0
    if (pointers.size) start()
    else gesture = null
    if (!picked || !onpick || !canvas) return
    const r = canvas.getBoundingClientRect()
    onpick({ X: ((e.clientX - r.left) / r.width) * canvas.width, Y: ((e.clientY - r.top) / r.height) * canvas.height })
  }

  function oncancel(e: PointerEvent) {
    pointers.delete(e.pointerId)
    gesture = null
  }

  function reset() {
    s = 1
    tx = 0
    ty = 0
  }
</script>

<div
  bind:this={view}
  class="relative overflow-hidden rounded-lg bg-bg-deep select-none"
  class:cursor-crosshair={onpick}
  style:touch-action={s > 1 ? 'none' : 'pan-y'}
  style:aspect-ratio={size.w ? `${size.w} / ${size.h}` : '4 / 3'}
  {onwheel}
  {onpointerdown}
  {onpointermove}
  {onpointerup}
  onpointercancel={oncancel}
  role="presentation"
>
  <div class="absolute inset-0 origin-top-left" style:transform="translate({tx}px, {ty}px) scale({s})">
    {#if src}
      <img
        {src}
        {alt}
        draggable="false"
        class="block size-full"
        bind:this={img}
        onload={() => {
          if (img) natural = { w: img.naturalWidth, h: img.naturalHeight }
        }}
      />
    {/if}
    <canvas bind:this={canvas} class="marks absolute inset-0 size-full"></canvas>
  </div>
  {#if s > 1}
    <button
      class="btn btn-sm absolute top-2 right-2 bg-surface-chip/90"
      onpointerdown={e => e.stopPropagation()}
      onclick={reset}
      title="Back to the whole image">{Math.round(s * 10) / 10}× · reset</button
    >
  {/if}
  {@render children?.()}
</div>
