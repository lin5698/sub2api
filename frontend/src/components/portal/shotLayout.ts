import type { Shot } from './projects'

export const shotSize = { width: 248, height: 220 }

// Keep the first grid positions compatible with existing projects. Larger boards
// grow in both directions. A dragged card can straddle more than one free slot.
export function nextShotPosition(shots: Shot[]) {
  const occupied = shots.map(({ x, y }) => ({ x, y }))
  const columns = Math.max(3, Math.ceil(Math.sqrt(shots.length + 1)))
  for (let index = 0; ; index++) {
    const x = (index % columns) * 310
    const y = Math.floor(index / columns) * 280
    const overlaps = occupied.some(p =>
      Math.abs(p.x - x) < shotSize.width + 24 && Math.abs(p.y - y) < shotSize.height + 24
    )
    if (!overlaps) return { x, y }
  }
}

export function shotReferences(shots: Shot[]) {
  const ids = new Set(shots.map(s => s.localId))
  return shots.flatMap(({ localId: target, reference_images, referenceSources }) => {
    const sources = new Set<string>()
    for (const ref of reference_images) {
      const source = ref.id && referenceSources?.[ref.id]
      if (source && source !== target && ids.has(source)) sources.add(source)
    }
    return Array.from(sources, source => ({ source, target }))
  })
}
