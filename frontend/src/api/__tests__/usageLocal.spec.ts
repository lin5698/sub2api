import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as dashboard from '@/api/admin/dashboard'
import * as adminUsage from '@/api/admin/usage'
import * as usage from '@/api/usage'

const { get, post } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, post } }))

const range = {
  start_time: '2026-12-20T07:05:08.276Z',
  end_time: '2026-12-21T07:05:08.276Z',
  timezone: 'Asia/Shanghai'
}

describe('local usage display requests', () => {
  beforeEach(() => {
    get.mockReset().mockResolvedValue({ data: {} })
    post.mockReset()
  })

  it.each([
    ['/admin/dashboard/stats', dashboard.getStats],
    ['/usage/dashboard/stats', usage.getDashboardStats]
  ] as const)('requests all local records for %s', async (path, request) => {
    await request()
    expect(get).toHaveBeenCalledWith(path, { params: { usage_basis: 'local' } })
  })

  it.each([
    ['/admin/dashboard/snapshot-v2', dashboard.getSnapshotV2],
    ['/admin/dashboard/trend', dashboard.getUsageTrend],
    ['/admin/dashboard/models', dashboard.getModelStats],
    ['/admin/dashboard/groups', dashboard.getGroupStats],
    ['/admin/dashboard/user-breakdown', dashboard.getUserBreakdown],
    ['/admin/dashboard/api-keys-trend', dashboard.getApiKeyUsageTrend],
    ['/admin/dashboard/users-trend', dashboard.getUserUsageTrend],
    ['/admin/dashboard/users-ranking', dashboard.getUserSpendingRanking],
    ['/admin/usage/stats', adminUsage.getStats],
    ['/usage/stats', usage.getStats],
    ['/usage/dashboard/snapshot-v2', usage.getDashboardSnapshotV2],
    ['/usage/dashboard/trend', usage.getDashboardTrend],
    ['/usage/dashboard/models', usage.getDashboardModels]
  ] as const)('keeps the full precise window for %s', async (path, request) => {
    await request(range)
    expect(get).toHaveBeenCalledWith(path, { params: { ...range, usage_basis: 'local' } })
    expect(range).not.toHaveProperty('usage_basis')
  })

  it('keeps period, inclusive dates and key filters', async () => {
    await usage.getStats('week', 4)
    expect(get).toHaveBeenLastCalledWith('/usage/stats', {
      params: { period: 'week', api_key_id: 4, usage_basis: 'local' }
    })
    await usage.getStatsByDateRange('2026-12-20', '2026-12-20', 4)
    expect(get).toHaveBeenLastCalledWith('/usage/stats', {
      params: { start_date: '2026-12-20', end_date: '2026-12-20', api_key_id: 4, usage_basis: 'local' }
    })
  })

  it('reads the owned key list and daily charges on the same local basis', async () => {
    post.mockResolvedValue({ data: { stats: {} } })
    const signal = new AbortController().signal
    await usage.getDashboardApiKeysUsage([7, 8], { signal })
    expect(post).toHaveBeenCalledWith('/usage/dashboard/api-keys-usage', { api_key_ids: [7, 8] }, {
      signal, params: { usage_basis: 'local' }
    })
    await usage.getMyApiKeyDailyUsage(7, 14)
    expect(get).toHaveBeenCalledWith('/user/api-keys/7/usage/daily', {
      params: { days: 14, usage_basis: 'local' }
    })
  })

  it.each([0, 100])('keeps a single request for %i owned key IDs', async count => {
    const ids = Array.from({ length: count }, (_, i) => i + 1)
    const data = { stats: {} }
    post.mockResolvedValue({ data })
    expect(await usage.getDashboardApiKeysUsage(ids)).toEqual(data)
    expect(post).toHaveBeenCalledTimes(1)
    expect(post.mock.calls[0][1]).toEqual({ api_key_ids: ids })
  })

  it('loads large key pages serially, preserving local charges and empty ownership results', async () => {
    const ids = Array.from({ length: 201 }, (_, i) => i + 1)
    const signal = new AbortController().signal
    const first = { api_key_id: 1, today_actual_cost: 0, total_actual_cost: 1.25 }
    const last = { api_key_id: 201, today_actual_cost: null, total_actual_cost: null }
    post.mockResolvedValueOnce({ data: { stats: { 1: first }, usage_basis: 'local' } })
      .mockResolvedValueOnce({ data: { stats: {} } })
      .mockResolvedValueOnce({ data: { stats: { 201: last }, usage_basis: 'local' } })

    const pending = usage.getDashboardApiKeysUsage(ids, { signal })
    expect(post).toHaveBeenCalledTimes(1)
    await expect(pending).resolves.toEqual({ stats: { 1: first, 201: last }, usage_basis: 'local' })
    expect(post).toHaveBeenCalledTimes(3)
    const config = { params: { usage_basis: 'local' }, signal }
    const path = '/usage/dashboard/api-keys-usage'
    expect(post).toHaveBeenNthCalledWith(1, path, { api_key_ids: ids.slice(0, 100) }, config)
    expect(post).toHaveBeenNthCalledWith(2, path, { api_key_ids: ids.slice(100, 200) }, config)
    expect(post).toHaveBeenNthCalledWith(3, path, { api_key_ids: [201] }, config)
  })

  it('propagates a failed key batch without returning partial totals or requesting later IDs', async () => {
    const ids = Array.from({ length: 201 }, (_, i) => i + 1)
    const error = new Error('usage unavailable')
    post.mockResolvedValueOnce({ data: { stats: {} } }).mockRejectedValueOnce(error)
    await expect(usage.getDashboardApiKeysUsage(ids)).rejects.toBe(error)
    expect(post).toHaveBeenCalledTimes(2)
  })

  it('does not mistake a malformed batch for an empty set of owned keys', async () => {
    const ids = Array.from({ length: 101 }, (_, i) => i + 1)
    post.mockResolvedValueOnce({ data: { stats: {} } }).mockResolvedValueOnce({ data: {} })
    await expect(usage.getDashboardApiKeysUsage(ids)).rejects.toThrow(/stats/i)
  })

  it('stops between key batches when a newer page cancels the request', async () => {
    const ids = Array.from({ length: 101 }, (_, i) => i + 1)
    const controller = new AbortController()
    post.mockResolvedValue({ data: { stats: {} } })
    const pending = usage.getDashboardApiKeysUsage(ids, { signal: controller.signal })
    controller.abort()
    await expect(pending).rejects.toMatchObject({ name: 'AbortError' })
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('keeps strict export requests separate', async () => {
    const params = { ...range, page: 2, require_complete: true }
    await adminUsage.list(params)
    await usage.query(params)
    expect(get).toHaveBeenCalledWith('/admin/usage', { params, signal: undefined })
    expect(get).toHaveBeenCalledWith('/usage', { params })
    expect(params).not.toHaveProperty('usage_basis')
  })
})
