import { computed, onBeforeUnmount, onMounted, shallowReactive } from 'vue'

type Edit = { undo: () => void; redo: () => void }

// Only editor commands enter history. A command keeps references to the affected shots so
// undoing a layout change cannot overwrite a result that arrived in the meantime.
export function useShotHistory(disabled: () => boolean) {
  const past = shallowReactive<Edit[]>([])
  const future = shallowReactive<Edit[]>([])
  function edit(redo: () => void, undo: () => void) {
    redo()
    past.push({ undo, redo })
    if (past.length > 50) past.shift()
    future.length = 0
  }
  function undo() {
    if (disabled()) return
    const step = past.pop()
    if (step) {
      step.undo()
      future.push(step)
    }
  }
  function redo() {
    if (disabled()) return
    const step = future.pop()
    if (step) {
      step.redo()
      past.push(step)
    }
  }
  function shortcuts(event: KeyboardEvent) {
    if (event.defaultPrevented || !event.ctrlKey && !event.metaKey || event.altKey || disabled()) return
    if ((event.target as Element | null)?.closest?.('input, textarea, select, [contenteditable], [role="dialog"], dialog')) return
    const key = event.key.toLowerCase()
    if (key !== 'z' && key !== 'y') return
    event.preventDefault()
    if (key === 'y' || event.shiftKey) redo()
    else undo()
  }
  onMounted(() => document.addEventListener('keydown', shortcuts))
  onBeforeUnmount(() => document.removeEventListener('keydown', shortcuts))
  return {
    edit, undo, redo, canUndo: computed(() => past.length > 0), canRedo: computed(() => future.length > 0),
    clear: () => { past.length = future.length = 0 }
  }
}
