import { describe, expect, it, vi } from 'vitest'
import { getCachePlan, saveCachePlan, type CachePlan } from '../cachePlan'
import { apiClient } from '../../client'

vi.mock('../../client', () => ({ apiClient: { get: vi.fn(), put: vi.fn() } }))

const plan: CachePlan = {
  mode: 'custom', target_pct: 95, model_targets: { 'model-a': 92.5 }, dynamic_enabled: false,
  window_hours: 24, loss_pct: 2, include_writes: false, show_to_users: false,
  upstream_multiplier: 0.2, margin_pct: 20
}

describe('cache plan scope', () => {
  it.each([null, 42])('reads and replaces the same scope %s', async id => {
    const answer = { plan, defaults: plan }
    vi.mocked(apiClient.get).mockResolvedValueOnce({ data: answer })
    vi.mocked(apiClient.put).mockResolvedValueOnce({ data: answer })
    expect(await getCachePlan(id)).toEqual(answer)
    expect(await saveCachePlan(id, plan)).toEqual(answer)
    const options = { params: id === null ? {} : { group_id: id } }
    expect(apiClient.get).toHaveBeenLastCalledWith('/admin/settings/cache-plan', options)
    expect(apiClient.put).toHaveBeenLastCalledWith('/admin/settings/cache-plan', plan, options)
  })

  it.each([0, -1, 1.5, NaN, Infinity, Number.MAX_SAFE_INTEGER + 1, undefined])('rejects invalid group %s before making a request', async id => {
    vi.clearAllMocks()
    await expect(getCachePlan(id as number)).rejects.toThrow(RangeError)
    await expect(saveCachePlan(id as number, plan)).rejects.toThrow(RangeError)
    expect(apiClient.get).not.toHaveBeenCalled()
    expect(apiClient.put).not.toHaveBeenCalled()
  })
})
