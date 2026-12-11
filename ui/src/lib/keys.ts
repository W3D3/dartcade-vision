// Keyboard shortcuts for a page: key → action, ignored while typing in a field.
export function shortcuts(map: () => Record<string, (() => void) | undefined>) {
  return (e: KeyboardEvent) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return
    const typing = (e.target instanceof HTMLInputElement && e.target.type !== 'checkbox') || e.target instanceof HTMLTextAreaElement
    if (typing) return
    const run = map()[e.key]
    if (!run) return
    e.preventDefault()
    run()
  }
}
