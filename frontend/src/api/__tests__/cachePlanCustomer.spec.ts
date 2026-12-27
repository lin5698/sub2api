import { describe, expect, it, vi } from 'vitest'
import { userGroupsAPI } from '../groups'

const get = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ apiClient: { get } }))

describe('customer cache plan request', () => {
  const period = {
    group_id: 7, window_hours: 24, start_time: '2026-12-25T01:00:00Z', end_time: '2026-12-26T01:00:00Z',
    requests: 37, eligible_tokens: 2_000_000, read_tokens: 400_000, additional_tokens: 1_500_000, include_writes: true
  }

  it('only supplies the selected group and abort signal for an opt-in period', async () => {
    const signal = new AbortController().signal
    get.mockResolvedValueOnce({ data: period })
    expect(await userGroupsAPI.getCachePlanPeriod(7, signal)).toEqual(period)
    expect(get).toHaveBeenLastCalledWith('/groups/cache-plan-previews/7/period', { signal })
  })

  it.each([0, -3, 5.2, Number.MAX_SAFE_INTEGER + 1])('never sends an invalid group %s', async id => {
    get.mockClear()
    await expect(userGroupsAPI.getCachePlanPeriod(id)).rejects.toThrow(RangeError)
    expect(get).not.toHaveBeenCalled()
  })

  it.each([null, { ...period, group_id: 8 }, { ...period, start_time: 'bad' }, { ...period, window_hours: 1 },
    { ...period, read_tokens: -1 }, { ...period, additional_tokens: 1_600_001 }, { ...period, include_writes: null },
    { ...period, requests: 0 }, { ...period, requests: Number.MAX_SAFE_INTEGER + 1 }])('rejects invalid period data %j', async data => {
    get.mockResolvedValueOnce({ data })
    await expect(userGroupsAPI.getCachePlanPeriod(7)).rejects.toThrow(TypeError)
  })

  it('uses the authenticated read-only endpoint without supplying an identity or group list', async () => {
    const data = [{ group_id: 7, target_pct: 95, include_writes: true, dynamic_enabled: false }]
    get.mockResolvedValueOnce({ data })
    const signal = new AbortController().signal
    expect(await userGroupsAPI.getCachePlanPreviews(signal)).toEqual(data)
    expect(get).toHaveBeenLastCalledWith('/groups/cache-plan-previews', { signal })
  })

  it.each([{ data: null }, { data: '<html></html>' }, { data: [null] }])('rejects invalid responses before rendering %j', async response => {
    get.mockResolvedValueOnce(response)
    await expect(userGroupsAPI.getCachePlanPreviews()).rejects.toThrow(TypeError)
  })
})
