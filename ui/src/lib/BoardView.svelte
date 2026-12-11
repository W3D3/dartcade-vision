<script lang="ts">
  // The board view (boardview.go): what changed in each camera, laid on the board, the tip where the
  // colours meet. A pick is a point on the board.
  import type { Point, Rings } from './api'
  import { boardViewFrom, boardViewTo, COLOURS, dartMarks, scaleFor, wires, type DartMarks } from './board'
  import ZoomView from './ZoomView.svelte'

  let { src, rings, dart, onpick }: { src: string | null; rings?: Rings; dart?: DartMarks; onpick?: (tip: Point) => void } = $props()

  // The image's width (BoardView's size); 720 until it loads
  let size = 720
</script>

<ZoomView
  {src}
  alt="Board view"
  width={720}
  height={720}
  draw={(g: CanvasRenderingContext2D, zoom: number) => {
    size = g.canvas.width
    const to = boardViewTo(size)
    const s = scaleFor(size, zoom, 720)
    wires(g, to, rings, COLOURS.wireFaint, s.line, true)
    if (dart) dartMarks(g, dart, to, null, s)
  }}
  onpick={onpick && ((p: Point) => onpick(boardViewFrom(size, p)))}
/>
<p class="mt-2 text-xs text-text-dim">
  What changed in
  <span class="text-[#ff5c5c]">camera 0</span>, <span class="text-[#5cff5c]">1</span> and <span class="text-[#7aa0ff]">2</span>, laid on the
  board: the tip is where they meet.
</p>
