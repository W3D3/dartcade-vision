// Whether the marks drawn over the images show (h hides them, to see what's under a wire)
export const marks = $state({ hidden: false })

export function toggleMarks() {
  marks.hidden = !marks.hidden
  document.body.classList.toggle('nomarks', marks.hidden)
}
