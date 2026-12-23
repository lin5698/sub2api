import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { openProjects, type Project, type ProjectSummary, type Shot } from './projects'
import { nextShotPosition } from './shotLayout'

export function newShot(shots: Shot[], prompt = ''): Shot {
  const localId = crypto.randomUUID()
  return {
    localId, custom_id: 'shot_' + localId, prompt, output_count: 1,
    reference_images: [], duration: 3, ...nextShotPosition(shots)
  }
}

export function appendCandidate(shot: Shot, url: string, prompt: string) {
  const index = (shot.outputs ??= []).push(url) - 1
  ;(shot.outputPrompts ??= [])[index] = prompt
  // A later result must never move a manually selected cover or the image under inspection.
  shot.previewIndex ??= index
  return index
}

export function useCanvasProject(
  userId: number, defaultTitle: () => string, onOpen: (project: Project, first: boolean) => void, flushViewport: () => void
) {
  const projects = ref<ProjectSummary[]>([])
  function fresh(): Project {
    const shot = newShot([])
    return {
      id: crypto.randomUUID(), title: defaultTitle() + ' ' + (projects.value.length + 1),
      shots: [shot], selectedId: shot.localId, zoom: 1, x: 20, y: 30, mode: 'studio'
    }
  }
  const project = ref(fresh())
  const opening = ref(true)
  const status = ref<'idle' | 'editing' | 'saving' | 'saved' | 'saveError' | 'loadError'>('idle')
  let db: Awaited<ReturnType<typeof openProjects>> | undefined
  let disposed = false
  let timer: ReturnType<typeof setTimeout> | undefined
  let revision = 0
  let dirty = false
  // A result for a different project may arrive while the user is switching projects. Queue
  // the read/modify/write together with activation, so neither operation overwrites the other.
  let queue = Promise.resolve()
  function ordered<T>(work: () => Promise<T>) {
    const next = queue.then(work)
    queue = next.then(() => undefined, () => undefined)
    return next
  }
  async function storage() {
    return db ??= await openProjects(userId)
  }
  async function write() {
    clearTimeout(timer)
    const version = revision
    const active = project.value
    status.value = 'saving'
    try {
      await (await storage()).save(active)
      const summary = { id: active.id, title: active.title }
      projects.value = [summary, ...projects.value.filter(p => p.id !== active.id)]
      if (revision === version) {
        dirty = false
        status.value = 'saved'
      }
    } catch (error) {
      dirty = true
      status.value = 'saveError'
      throw error
    }
  }
  // Page hide can happen before the deep watcher or the end of a trackpad gesture.
  function moveViewport(value: Pick<Project, 'x' | 'y' | 'zoom'>) {
    if (opening.value) return
    Object.assign(project.value, value)
    dirty = true
    revision++
  }
  function checkpoint() {
    flushViewport()
    return ordered(write)
  }
  function flush() {
    if (opening.value) return
    flushViewport()
    if (dirty) void ordered(write).catch(() => { /* displayed in the project toolbar */ })
  }
  function visibilityChanged() {
    if (document.visibilityState === 'hidden') flush()
  }
  watch(project, () => {
    if (opening.value || disposed) return
    revision++
    dirty = true
    if (status.value !== 'saveError') status.value = 'editing'
    clearTimeout(timer)
    timer = setTimeout(flush, 400)
  }, { deep: true })
  function activate(next: Project, first: boolean) {
    project.value = next
    const current = project.value
    if (!current.shots.some(s => s.localId === current.selectedId)) current.selectedId = current.shots[0].localId
    for (const shot of current.shots) {
      if (shot.run?.pending) {
        shot.run.pending = false
        shot.run.uncertain = true
      }
    }
    onOpen(current, first)
  }
  const initialized = ordered(async () => {
    try {
      const connection = await storage()
      const [list, id] = await Promise.all([connection.list(), connection.lastId()])
      projects.value = list
      const recent = id && await connection.load(id)
      if (disposed) return
      activate(recent || fresh(), true)
      status.value = recent ? 'saved' : 'idle'
    } catch {
      if (!disposed) onOpen(project.value, true)
      status.value = 'loadError'
    } finally {
      await nextTick()
      opening.value = false
    }
  })
  async function open(id?: string) {
    if (opening.value || id === project.value.id) return
    flushViewport()
    opening.value = true
    try {
      await ordered(async () => {
        if (dirty) await write()
        const next = id ? await (await storage()).load(id) : fresh()
        if (!next) throw new Error('Project unavailable')
        activate(next, false)
        await nextTick()
        await write()
      })
    } catch {
      if (status.value !== 'saveError') status.value = 'loadError'
    } finally {
      opening.value = false
    }
  }
  async function receiveBatchResult(projectId: string, shotId: string, itemId: string, url: string, prompt: string) {
    await initialized
    return ordered(async () => {
      if (disposed) return false
      const active = projectId === project.value.id
      const connection = await storage()
      const target = active ? project.value : await connection.load(projectId)
      if (!target) return false
      let shot = target.shots.find(s => s.localId === shotId) ?? target.recovered?.find(s => s.localId === shotId)
      if (!shot) {
        // A deleted shot's images remain in the gallery, outside the user's storyboard.
        shot = { ...newShot([], prompt), localId: shotId }
        ;(target.recovered ??= []).push(shot)
      }
      if (shot.batchResults?.[itemId] == null) {
        const index = appendCandidate(shot, url, prompt)
        ;(shot.batchResults ??= {})[itemId] = index
      } else if (!active || !dirty) return true
      if (active) await write()
      else await connection.save(target, { activate: false })
      return true
    })
  }
  onMounted(() => {
    window.addEventListener('pagehide', flush)
    document.addEventListener('visibilitychange', visibilityChanged)
  })
  onBeforeUnmount(() => {
    disposed = true
    clearTimeout(timer)
    window.removeEventListener('pagehide', flush)
    document.removeEventListener('visibilitychange', visibilityChanged)
    flush()
    void queue.then(() => db?.close())
  })
  return { project, projects, opening, status, open, checkpoint, receiveBatchResult, moveViewport }
}
