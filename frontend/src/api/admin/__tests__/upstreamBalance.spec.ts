import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  listBalances, refreshBalances, saveBalance, testBalance,
  type BalanceQuery, type BalanceSettings
} from '../upstreamBalance'

const { get, post, put } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('../../client', () => ({ apiClient: { get, post, put } }))

const draft: BalanceSettings = Object.freeze({
  template: 'newapi', threshold: 3.5, interval_minutes: 15, version: 4, user_id: 81,
  access_token: 'synthetic-draft-value', expected_source: 'upstream.example.test', target_revision: 'revision-4'
})

describe('admin account upstream balance API', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  it.each([12, 'ungrouped'])('reads snapshots for group %s without putting draft credentials or paging in the query', async group => {
    const signal = new AbortController().signal
    const filters: BalanceQuery = {
      platform: 'anthropic', type: 'apikey', status: 'active', group, search: 'primary', privacy_mode: '__unset__'
    }
    // Structurally typed objects may still carry settings from a form at runtime.
    const form = { ...filters, ...draft, page: 2, sort_by: 'name', balance_status: 'low' }
    const result = { items: [], wallet_total: null, wallet_count: 0, excluded_count: 0 }
    get.mockResolvedValueOnce({ data: result })

    await expect(listBalances(form, signal)).resolves.toEqual(result)
    expect(get).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledWith('/admin/accounts/upstream-balances', { params: filters, signal })
    expect(get.mock.calls[0][1].signal).toBe(signal)
    expect(post).not.toHaveBeenCalled()
    expect(put).not.toHaveBeenCalled()
  })

  it('posts only the explicit account IDs and returns all batch counters', async () => {
    const signal = new AbortController().signal
    const result = { queried: 2, updated: 1, failed: 1, skipped: 1 }
    post.mockResolvedValueOnce({ data: result })

    await expect(refreshBalances([7, 19, 53], signal)).resolves.toEqual(result)
    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith('/admin/accounts/upstream-balances/refresh',
      { account_ids: [7, 19, 53] }, { signal, timeout: 60_000 })
    expect(post.mock.calls[0][2].signal).toBe(signal)
  })

  it('saves the versioned settings and target binding in the body without testing or refreshing', async () => {
    const signal = new AbortController().signal
    put.mockResolvedValueOnce({ data: null })

    await expect(saveBalance(19, draft, signal)).resolves.toBeUndefined()
    expect(put).toHaveBeenCalledTimes(1)
    expect(put).toHaveBeenCalledWith('/admin/accounts/19/upstream-balance', draft, { signal })
    expect(put.mock.calls[0][2].signal).toBe(signal)
    expect(get).not.toHaveBeenCalled()
    expect(post).not.toHaveBeenCalled()
  })

  it('tests a draft once with its own timeout and returns a zero balance without saving it', async () => {
    const signal = new AbortController().signal
    const reading = { kind: 'wallet', amount: 0, unit: 'USD' }
    post.mockResolvedValueOnce({ data: reading })

    await expect(testBalance(19, draft, signal)).resolves.toEqual(reading)
    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith('/admin/accounts/19/upstream-balance/test', draft, { signal, timeout: 20_000 })
    expect(post.mock.calls[0][2].signal).toBe(signal)
    expect(get).not.toHaveBeenCalled()
    expect(put).not.toHaveBeenCalled()
  })

  it('preserves access denial and version conflicts for the caller without retrying', async () => {
    const denied = { status: 403 }
    const conflict = { status: 409 }
    get.mockRejectedValueOnce(denied)
    put.mockRejectedValueOnce(conflict)
    await expect(listBalances({})).rejects.toBe(denied)
    await expect(saveBalance(19, draft)).rejects.toBe(conflict)
    expect(get).toHaveBeenCalledTimes(1)
    expect(put).toHaveBeenCalledTimes(1)
  })
})
