import { describe, expect, it, vi } from 'vitest'
import type { BatchImageJob, BatchImageItem } from '@/api/batchImage'
import { batchSlots, evaluateFamily, makeRetry, readItems, readHistory, BatchRecoveryError } from '../recovery'

const api = vi.hoisted(() => ({ listBatchImageJobs: vi.fn(), listBatchImageItems: vi.fn() }))
vi.mock('@/api/batchImage', () => api)
const refs = [
  { id: 'one', mime_type: 'image/png', data: 'YWJj' },
  { id: 'two', mime_type: 'image/webp', data: 'ZGVm' },
]
const intent = {
  id: 'initial', keyId: 7, projectId: 'original', shotIds: ['a', 'b'],
  payload: { model: 'sample', response_mime_type: 'image/jpeg', image_size: '1K', items: [
    { custom_id: 'pond', prompt: 'A lake', output_count: 2, reference_images: refs },
    { custom_id: 'star_retry_abc', prompt: 'A star' },
  ] },
}
const parent = { id: 'base', model: 'sample', status: 'completed', item_count: 3, success_count: 1, fail_count: 2, created_at: 20 } as BatchImageJob
const child = { ...parent, id: 'child', parent_batch_id: parent.id, item_count: 1, fail_count: 0, success_count: 1, created_at: 21 }
const image = (custom_id: string, status = 'succeeded') => ({ custom_id, status, image_count: status === 'succeeded' ? 1 : 0 }) as BatchImageItem
const originals = [image('pond_01', 'failed'), image('pond_02'), image('star_retry_abc', 'failed')]
const rows = [{ job: parent, items: originals }, { job: child, items: [image('star_retry_abc_retry_xyz_retry_1')] }]

describe('batch retry slots', () => {
  it('resolves old retry suffixes, including a real original ID containing a suffix, and never duplicates success', () => {
    const family = evaluateFamily([...rows, { job: { ...child, id: 'another' }, items: [image('star_retry_abc')] }])
    expect(family.succeeded.size).toBe(2)
    expect(family.failed).toEqual(['pond_01'])
    expect(family.recovered.has('star_retry_abc')).toBe(true)
    const retry = makeRetry(intent, family, parent, 'Repeat')
    expect(retry.payload).toMatchObject({ model: 'sample', parent_batch_id: 'base', response_mime_type: 'image/jpeg', items: [
      { custom_id: 'pond_01', prompt: 'A lake', reference_images: refs, output_count: 1 },
    ] })
    expect(retry.shotIds).toEqual(['a'])
    expect(retry.projectId).toBe('original')
    expect(retry.id).not.toBe(intent.id)
    expect(intent.payload.items[0].output_count).toBe(2)
  })
  it('keeps the original provider selection policy so a retry follows the quoted route', () => {
    const previous = { ...parent, provider: 'vertex' }
    const family = evaluateFamily(rows)
    expect(makeRetry(intent, family, previous, 'Retry').payload).not.toHaveProperty('provider')
    const pinned = { ...intent, payload: { ...intent.payload, provider: 'gemini_api' } }
    expect(makeRetry(pinned, family, previous, 'Retry').payload.provider).toBe('gemini_api')
  })
  it('does not use a partial family or unknown items to construct a retry', () => {
    for (const bad of [[], [image('unknown')], [image('pond_01', 'mystery')], [image('pond_01', 'failed')]]) {
      const family = evaluateFamily([rows[0], { job: child, items: bad }])
      expect(family.complete).toBe(false)
      expect(() => makeRetry(intent, family, parent, 'Retry')).toThrow(BatchRecoveryError)
    }
  })
  it('refuses missing input and malformed references, even if a prompt is available', () => {
    const invalid = structuredClone(intent)
    invalid.payload.items[0].reference_images![0].data = ''
    expect(() => makeRetry(invalid, evaluateFamily(rows), parent, 'Retry')).toThrow(BatchRecoveryError)
    expect(() => makeRetry(undefined, evaluateFamily(rows), parent, 'Retry')).toThrow(BatchRecoveryError)
  })
  it('detects collisions after expansion before creating a job', () => {
    const bad = structuredClone(intent)
    bad.payload.items[1].custom_id = 'pond_01'
    expect(() => batchSlots(bad)).toThrow(BatchRecoveryError)
  })
  it('uses the original slot number instead of the position in a retry', () => {
    const family = evaluateFamily([rows[0], { job: child, items: [image('pond_01')] }])
    const retry = makeRetry(intent, family, parent, 'Repeat')
    expect(retry.slotNumbers).toEqual([3])
    expect(retry.shotIds).toEqual(['b'])
    expect(retry.payload.items[0].custom_id).toBe('star_retry_abc')
  })
  it('never retries pending or unknown child slots and preserves unrelated failed slots', () => {
    const family = evaluateFamily([rows[0], { job: { ...child, status: 'running', success_count: 0 }, items: [image('pond_01', 'pending')] }])
    expect(family.failed).toEqual(['star_retry_abc'])
    expect(family.pending.has('pond_01')).toBe(true)
    expect(family.succeeded.size).toBe(1)
  })
})

describe('batch pagination', () => {
  it('joins descendants on a different page and includes all item pages', async () => {
    api.listBatchImageJobs.mockResolvedValueOnce({ data: [child], has_more: true }).mockResolvedValueOnce({ data: [parent], has_more: false })
    api.listBatchImageItems.mockResolvedValueOnce({ data: originals.slice(0, 1), has_more: true }).mockResolvedValueOnce({ data: originals.slice(1), has_more: false })
    expect((await readHistory('key', 2, {})).map(job => job.id)).toEqual(['child', 'base'])
    expect(await readItems('key', 'base')).toEqual(originals)
    expect(api.listBatchImageJobs).toHaveBeenLastCalledWith('key', expect.objectContaining({ cursor: '1' }))
    expect(api.listBatchImageItems).toHaveBeenLastCalledWith('key', 'base', '', 1)
  })
  it('fails closed if the server does not advance a page', async () => {
    api.listBatchImageJobs.mockResolvedValue({ data: [child], has_more: true })
    api.listBatchImageItems.mockResolvedValue({ data: [image('pond_01')], has_more: true })
    await expect(readHistory('key', 2, {})).rejects.toThrow(BatchRecoveryError)
    await expect(readItems('key', 'base')).rejects.toThrow(BatchRecoveryError)
  })
})
