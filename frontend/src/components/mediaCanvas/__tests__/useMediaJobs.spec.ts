import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { keysAPI } from '@/api/keys'
import type { MediaRequest } from '@/api/mediaCanvas'
import { useMediaJobs, type StoredMediaJob } from '../useMediaJobs'

vi.mock('@/api/keys', () => ({ keysAPI: { getById: vi.fn() } }))

const video: MediaRequest = { kind: 'video', prompt: 'Dawn', model: 'grok-imagine-video', keyId: 7 }
const image: MediaRequest = { ...video, kind: 'image', model: 'gpt-image-1' }
const fetchMock = vi.fn()
const revoke = vi.fn()
const preview = vi.fn(() => 'blob:local')
const json = (body: unknown) => new Response(JSON.stringify(body))
const done = () => json({ status: 'done', video: { url: 'https://example.org/generated.mp4' } })
const content = () => new Response('movie', { headers: { 'Content-Type': 'video/mp4' } })
const methods = () => fetchMock.mock.calls.map(([, options]) => options.method)
const active = { id: 7, key: 'secret-fixture', status: 'active' }
type Snapshot = Record<string, StoredMediaJob>
let wrapper: VueWrapper

function workspace(onCheckpoint?: (jobs: Snapshot) => Promise<void>) {
  let media!: ReturnType<typeof useMediaJobs>
  wrapper = mount(defineComponent({
    setup() {
      media = useMediaJobs(onCheckpoint)
      return () => null
    }
  }))
  return media
}

function barrier() {
  let allow!: () => void
  const blocked = new Promise<void>(resolve => { allow = resolve })
  return { allow, blocked }
}

beforeEach(() => {
  vi.stubGlobal('fetch', fetchMock)
  vi.stubGlobal('URL', class extends URL {
    static createObjectURL = preview
    static revokeObjectURL = revoke
  })
  vi.mocked(keysAPI.getById).mockResolvedValue(active as never)
})
afterEach(() => {
  if (wrapper?.exists()) wrapper.unmount()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.clearAllMocks()
  fetchMock.mockReset()
})

describe('project media recovery', () => {
  it('saves before charging and before polling, and restores an accepted task with GET only', async () => {
    const intent = barrier()
    const accepted = barrier()
    const saves: Snapshot[] = []
    const media = workspace(async jobs => {
      saves.push(jobs)
      if (saves.length === 1) await intent.blocked
      if (saves.length === 2) await accepted.blocked
    })
    fetchMock.mockResolvedValueOnce(json({ request_id: 'accepted-7' }))
      .mockResolvedValueOnce(json({ status: 'pending' }))
    const run = media.run('a', 'shot-1', { ...video, key: 'secret-fixture' } as MediaRequest)
    void media.run('another', 'shot-1', video)
    await flushPromises()
    expect(saves).toHaveLength(1)
    expect(saves[0].a.request).toEqual(video)
    expect(fetchMock).not.toHaveBeenCalled()
    intent.allow()
    await flushPromises()
    expect(methods()).toEqual(['POST'])
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({
      model: video.model, prompt: video.prompt, duration: 8, resolution: '480p'
    })
    expect(saves[0].a.taskId).toBeUndefined()
    expect(saves[1].a.taskId).toBe('accepted-7')
    accepted.allow()
    await flushPromises()
    expect(methods()).toEqual(['POST', 'GET'])
    wrapper.unmount()
    await run
    expect(saves).toHaveLength(2)
    expect(fetchMock.mock.calls[1][1].signal.aborted).toBe(true)

    const restored = workspace(async jobs => { saves.push(jobs) })
    restored.restore(saves[1])
    expect(restored.jobs.a.state).toBe('stopped')
    expect(restored.busy('shot-1')).toBe(false)
    expect(methods()).toEqual(['POST', 'GET'])
    fetchMock.mockResolvedValueOnce(done()).mockResolvedValueOnce(content())
    await Promise.all([restored.resume('a'), restored.resume('a')])
    await flushPromises()
    expect(methods()).toEqual(['POST', 'GET', 'GET', 'GET'])
    expect(fetchMock.mock.calls[2][0]).toBe(location.origin + '/v1/videos/accepted-7')
    expect(keysAPI.getById).toHaveBeenLastCalledWith(7)
    expect(restored.jobs.a.url).toBe('blob:local')
    const saved = saves.at(-1)!
    expect(saved.a).toMatchObject({ state: 'done', taskId: 'accepted-7', filename: 'canvas-a.mp4' })
    expect(saved.a.blob?.type).toBe('video/mp4')
    expect(JSON.stringify(saved)).not.toContain('secret-fixture')
    expect(saved.a).not.toHaveProperty('url')
    restored.reset()
    expect(revoke).toHaveBeenCalledWith('blob:local')
    restored.restore(saved)
    expect(restored.jobs.a.url).toBe('blob:local')
    expect(preview).toHaveBeenCalledTimes(2)
    await restored.resume('a')
    await restored.run('a', 'shot-1', video)
    expect(methods()).toEqual(['POST', 'GET', 'GET', 'GET'])
  })

  it('marks no-ID interruptions for verification and never replays their original request', async () => {
    const saves: Snapshot[] = []
    const media = workspace(async jobs => { saves.push(jobs) })
    fetchMock.mockRejectedValueOnce(new TypeError('network disconnected'))
    await media.run('a', 'shot-1', video)
    expect(saves.at(-1)?.a.state).toBe('uncertain')
    media.restore({ ...saves[0], b: { source: 'shot-2', request: image, state: 'waiting' } })
    expect(media.jobs.a.state).toBe('uncertain')
    expect(media.jobs.b.state).toBe('uncertain')
    await media.resume('a')
    await media.resume('b')
    await media.run('a', 'shot-1', video)
    expect(methods()).toEqual(['POST'])
  })

  it('resumes a retired catalog model with its saved task ID without looking up models or starting a job', async () => {
    const media = workspace()
    media.restore({ a: { request: { ...video, model: 'retired/clip+custom-v1' }, source: 'old-shot', taskId: 'original-42', state: 'waiting' } })
    fetchMock.mockResolvedValueOnce(done()).mockResolvedValueOnce(content())
    await media.resume('a')
    expect(methods()).toEqual(['GET', 'GET'])
    expect(fetchMock.mock.calls[0][0]).toBe(location.origin + '/v1/videos/original-42')
    expect(media.jobs.a.state).toBe('done')
  })

  it('checks the originally quoted group at submission without persisting it as a recovery constraint', async () => {
    const saves: Snapshot[] = []
    const media = workspace(async jobs => { saves.push(jobs) })
    vi.mocked(keysAPI.getById).mockResolvedValueOnce({ ...active, group_id: 8 } as never)
    await media.run('a', 'shot-1', { ...video, groupId: 7 })
    expect(fetchMock).not.toHaveBeenCalled()
    expect(media.jobs.a.state).toBe('rejected')
    expect(saves.at(-1)?.a.request).toEqual(video)
  })

  it('blocks a create if the intent cannot be saved and retains IDs when a later save fails', async () => {
    const save = vi.fn().mockRejectedValueOnce(new Error('quota')).mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(new Error('quota')).mockResolvedValue(undefined)
    const media = workspace(save)
    await media.run('a', 'shot-1', video)
    expect(media.jobs.a.state).toBe('unsaved')
    expect(fetchMock).not.toHaveBeenCalled()
    fetchMock.mockResolvedValueOnce(json({ request_id: 'known-1' }))
    await media.run('b', 'shot-1', video)
    expect(methods()).toEqual(['POST'])
    expect(media.snapshot().b).toMatchObject({ state: 'unsaved', taskId: 'known-1' })
    fetchMock.mockResolvedValueOnce(done()).mockResolvedValueOnce(content())
    await media.resume('b')
    expect(methods()).toEqual(['POST', 'GET', 'GET'])
  })

  it('checkpoints stop and discard, and ignores a late completion after switching projects', async () => {
    const saves: Snapshot[] = []
    const media = workspace(async jobs => { saves.push(jobs) })
    const late = barrier()
    fetchMock.mockResolvedValueOnce(json({ id: 'before' }))
      .mockResolvedValueOnce(json({ status: 'pending' }))
      .mockResolvedValueOnce(done())
      .mockImplementationOnce(async () => { await late.blocked; return content() })
    const run = media.run('a', 'shot-1', video)
    await flushPromises()
    media.stop('a')
    await run
    expect(saves.at(-1)?.a).toMatchObject({ state: 'stopped', taskId: 'before' })
    const resume = media.resume('a')
    await flushPromises()
    media.restore({ a: { request: video, source: 'other', taskId: 'after', state: 'stopped' } })
    const count = saves.length
    late.allow()
    await resume
    expect(saves).toHaveLength(count)
    expect(media.jobs.a).toMatchObject({ source: 'other', state: 'stopped', taskId: 'after' })
    expect(preview).not.toHaveBeenCalled()
    media.discard('a')
    await flushPromises()
    expect(saves.at(-1)).toEqual({})
  })

  it('aborts on timeout and makes the persisted ID available again without a new POST', async () => {
    vi.useFakeTimers()
    const saves: Snapshot[] = []
    const media = workspace(async jobs => { saves.push(jobs) })
    fetchMock.mockResolvedValueOnce(json({ request_id: 'timeout-1' }))
      .mockImplementationOnce((_, { signal }) => new Promise((_resolve, reject) => {
        signal.addEventListener('abort', () => reject(signal.reason))
      }))
    const run = media.run('a', 'shot-1', video)
    await vi.advanceTimersByTimeAsync(600_000)
    await run
    expect(saves.at(-1)?.a).toMatchObject({ state: 'timeout', taskId: 'timeout-1' })
    expect(methods()).toEqual(['POST', 'GET'])
    expect(vi.getTimerCount()).toBe(0)
  })

  it('does not send a request from a previous project after its save finishes', async () => {
    const first = barrier()
    const media = workspace(() => first.blocked)
    const run = media.run('a', 'shot-1', video)
    media.reset()
    first.allow()
    await run
    expect(fetchMock).not.toHaveBeenCalled()
    expect(media.snapshot()).toEqual({})
  })
})
