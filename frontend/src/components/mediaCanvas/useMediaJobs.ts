import { onBeforeUnmount, reactive } from 'vue'
import { generateMedia, MediaError, type MediaRequest } from '@/api/mediaCanvas'

export type StoredMediaJob = {
  source: string
  request: MediaRequest
  state: 'waiting' | 'done' | 'failed' | 'stopped' | 'timeout' | 'invalid' | 'rejected' | 'uncertain' | 'unsaved'
  taskId?: string
  blob?: Blob
  filename?: string
}

type Result = StoredMediaJob & { url?: string }
type Snapshot = Record<string, StoredMediaJob>

// Pick fields explicitly so neither a live object URL nor credentials can enter the project.
function copyRequest({ kind, prompt, model, keyId }: MediaRequest): MediaRequest {
  return { kind, prompt, model, keyId }
}

function copyJob({ source, request, state, taskId, blob, filename }: StoredMediaJob): StoredMediaJob {
  return { source, request: copyRequest(request), state, taskId, blob, filename }
}

export function useMediaJobs(onCheckpoint?: (snapshot: Snapshot) => Promise<void>) {
  const jobs = reactive<Record<string, Result>>(Object.create(null))
  const pending = new Map<string, { controller: AbortController; timer: ReturnType<typeof setTimeout> }>()

  function snapshot(): Snapshot {
    return Object.fromEntries(Object.entries(jobs).map(([id, job]) => [id, copyJob(job)]))
  }

  async function checkpoint() {
    try {
      await onCheckpoint?.(snapshot())
      return true
    } catch {
      // The project owner presents the storage error and offers a retry. Never create
      // a paid job or start polling an unsaved task ID after a failed write.
      return false
    }
  }

  function busy(source: string) {
    return Object.values(jobs).some(job => job.source === source && job.state === 'waiting')
  }

  function cancelWait(id: string) {
    const active = pending.get(id)
    if (!active) return
    clearTimeout(active.timer)
    pending.delete(id)
    active.controller.abort()
  }

  function stop(id: string, timeout = false) {
    if (!pending.has(id)) return
    cancelWait(id)
    jobs[id].state = !jobs[id].taskId ? 'uncertain' : timeout ? 'timeout' : 'stopped'
    void checkpoint()
  }

  function release(id: string) {
    cancelWait(id)
    const url = jobs[id].url
    if (url) URL.revokeObjectURL(url)
    delete jobs[id]
  }

  function discard(id: string) {
    if (!jobs[id]) return
    release(id)
    void checkpoint()
  }

  // Switching projects and unmounting release browser resources only. Do not write
  // an empty project or turn an accepted server task into a cancelled task.
  function reset() {
    Object.keys(jobs).forEach(release)
  }

  function restore(saved: Snapshot) {
    reset()
    for (const [id, entry] of Object.entries(saved)) {
      const job: Result = copyJob(entry)
      if (job.blob) {
        job.url = URL.createObjectURL(job.blob)
        job.state = 'done'
      } else if (job.state === 'waiting' || job.state === 'done') {
        job.state = job.taskId ? 'stopped' : 'uncertain'
      }
      jobs[id] = job
    }
  }

  async function execute(id: string, groupId?: number) {
    const job = jobs[id]
    job.state = 'waiting'
    const controller = new AbortController()
    const { signal } = controller
    const timer = setTimeout(() => stop(id, true), 600_000)
    pending.set(id, { controller, timer })
    try {
      if (!(await checkpoint())) {
        if (!signal.aborted) job.state = 'unsaved'
        return
      }
      if (signal.aborted) return
      const blob = await generateMedia({ ...job.request, groupId }, signal, async taskId => {
        if (signal.aborted || job.taskId) return
        job.taskId = taskId
        if (!(await checkpoint()) && !signal.aborted) {
          job.state = 'unsaved'
          controller.abort()
        }
      }, job.taskId)
      if (signal.aborted) return
      job.blob = blob
      job.filename = `canvas-${id}.${blob.type.split('/')[1]}`
      job.url = URL.createObjectURL(blob)
      job.state = 'done'
    } catch (error) {
      if (signal.aborted) return
      const code = error instanceof MediaError ? error.code : 'failed'
      job.state = !job.taskId && code !== 'rejected' ? 'uncertain' : code
    } finally {
      clearTimeout(timer)
      if (pending.get(id)?.controller === controller) pending.delete(id)
    }
    await checkpoint()
  }

  async function run(id: string, source: string, request: MediaRequest) {
    if (jobs[id] || busy(source)) return
    jobs[id] = { source, request: copyRequest(request), state: 'waiting' }
    await execute(id, request.groupId)
  }

  async function resume(id: string) {
    const job = jobs[id]
    if (!job?.taskId || job.request.kind !== 'video' || job.blob || busy(job.source)) return
    await execute(id)
  }

  onBeforeUnmount(reset)
  return { jobs, busy, stop, discard, run, resume, snapshot, restore, reset }
}
