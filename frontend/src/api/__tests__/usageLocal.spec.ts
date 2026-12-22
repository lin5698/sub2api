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

  it('keeps strict export requests separate', async () => {
    const params = { ...range, page: 2, require_complete: true }
    await adminUsage.list(params)
    await usage.query(params)
    expect(get).toHaveBeenCalledWith('/admin/usage', { params, signal: undefined })
    expect(get).toHaveBeenCalledWith('/usage', { params })
    expect(params).not.toHaveProperty('usage_basis')
  })
})
