import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, ref, type EffectScope } from 'vue'
import type { BalanceItem, BalanceList, BalanceQuery } from '@/api/admin/upstreamBalance'
import { useUpstreamBalances } from '../useUpstreamBalances'

const api = vi.hoisted(() => ({ listBalances: vi.fn(), refreshBalances: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { upstreamBalance: api } }))

function item(id: number, source = id): BalanceItem {
  return {
    account_id: id, name: 'account-' + id, platform: 'anthropic', account_type: 'apikey',
    source: 'example.test', source_id: source, shared: 1, templates: ['sub2api'], template: 'sub2api',
    threshold: 10, interval_minutes: 0, version: 1, has_access_token: false, state: 'ok'
  }
}
const list = (...items: BalanceItem[]): BalanceList => ({ items, wallet_total: null, wallet_count: 0, excluded_count: 0 })
let scope: EffectScope
beforeEach(() => {
  vi.resetAllMocks()
  scope = effectScope()
  api.refreshBalances.mockImplementation(async (ids: number[]) => ({ queried: ids.length, updated: ids.length, failed: 0, skipped: 0 }))
})
afterEach(() => scope.stop())

function setup(query = ref<BalanceQuery>({})) {
  return scope.run(() => useUpstreamBalances(query))!
}

describe('upstream balance snapshots', () => {
  it.each([[[]], [{ items: [null] }], [{ items: [{ account_id: 1 }] }]])('isolates invalid snapshots from the table and recovers on retry (%#)', async invalid => {
    api.listBalances.mockResolvedValueOnce(invalid).mockResolvedValueOnce(list(item(1)))
    const balances = setup()
    await balances.load()
    expect(balances.error.value).toBe(true)
    expect(balances.data.value).toBeNull()
    expect(balances.byId.value.size).toBe(0)
    await balances.load()
    expect(balances.error.value).toBe(false)
    expect(balances.byId.value.get(1)?.name).toBe('account-1')
  })

  it('deduplicates by source across pages, marks all peers busy and queries at most 12 sources per call', async () => {
    const items = Array.from({ length: 14 }, (_, i) => item(i + 1))
    items.push(item(15, 1), { ...item(16), template: '', state: 'off' }, { ...item(17), state: 'unsupported' })
    api.listBalances.mockResolvedValue(list(...items))
    const balances = setup()
    await balances.load()
    expect(api.refreshBalances).not.toHaveBeenCalled()
    const request = balances.refresh([15, ...items.map(i => i.account_id)])
    expect(api.refreshBalances).toHaveBeenCalledTimes(1)
    expect(balances.busy.value).toEqual(new Set([...Array.from({ length: 14 }, (_, i) => i + 1), 15]))
    expect(await request).toEqual({ queried: 14, updated: 14, failed: 0, skipped: 0 })
    expect(api.refreshBalances.mock.calls.map(([ids]) => ids)).toEqual([[15,2,3,4,5,6,7,8,9,10,11,12], [13,14]])
    expect(balances.busy.value.size).toBe(0)
    expect(api.listBalances).toHaveBeenCalledTimes(2)
  })

  it('never expands a missing, disabled or empty selection into the full pool', async () => {
    api.listBalances.mockResolvedValue(list(item(1), { ...item(2), template: '', state: 'off' }))
    const balances = setup()
    await balances.load()
    expect(await balances.refresh([999, 2])).toBe('empty')
    expect(await balances.refresh([])).toBe('empty')
    expect(api.refreshBalances).not.toHaveBeenCalled()
  })

  it('discards late responses and clears old balances immediately on account filter changes', async () => {
    const query = ref<BalanceQuery>({ group: '1' })
    let resolve!: (data: BalanceList) => void
    api.listBalances.mockResolvedValueOnce(list(item(1)))
      .mockReturnValueOnce(new Promise<BalanceList>(done => { resolve = done }))
      .mockResolvedValueOnce(list(item(2)))
    const balances = setup(query)
    await balances.load()
    const pending = balances.load()
    query.value = { group: '2' }
    expect(balances.data.value).toBeNull()
    expect(api.listBalances.mock.calls[1][1].aborted).toBe(true)
    await balances.load()
    resolve(list(item(1)))
    await pending
    expect(balances.byId.value.has(1)).toBe(false)
    expect(balances.byId.value.has(2)).toBe(true)
  })

  it('drops stale results on failure, allows retry and hides controls if access is revoked', async () => {
    api.listBalances.mockResolvedValue(list(item(1)))
    const balances = setup()
    await balances.load()
    api.listBalances.mockRejectedValueOnce({ status: 503 })
    await balances.load()
    expect(balances.error.value).toBe(true)
    expect(balances.data.value).toBeNull()
    await balances.refresh([1])
    expect(api.refreshBalances).not.toHaveBeenCalled()
    await balances.load()
    api.refreshBalances.mockRejectedValueOnce({ status: 403 })
    await balances.refresh([1])
    expect(balances.available.value).toBe(false)
    expect(balances.data.value).toBeNull()
    await balances.load()
    expect(api.listBalances).toHaveBeenCalledTimes(3)
  })

  it('stops the next batch after unmount even when the transport ignores abort', async () => {
    api.listBalances.mockResolvedValue(list(...Array.from({ length: 13 }, (_, i) => item(i + 1))))
    const balances = setup()
    await balances.load()
    const pending = balances.refresh([...balances.byId.value.keys()])
    scope.stop()
    expect(api.refreshBalances.mock.calls[0][1].aborted).toBe(true)
    await pending
    expect(api.refreshBalances).toHaveBeenCalledTimes(1)
    expect(api.listBalances).toHaveBeenCalledTimes(1)
  })

  it('does not report a completed refresh for a different pool while reloading its snapshots', async () => {
    const query = ref<BalanceQuery>({ group: '1' })
    let resolve!: (data: BalanceList) => void
    api.listBalances.mockResolvedValueOnce(list(item(1)))
      .mockReturnValueOnce(new Promise<BalanceList>(done => { resolve = done }))
    const balances = setup(query)
    await balances.load()
    const pending = balances.refresh([1])
    await Promise.resolve()
    expect(api.listBalances).toHaveBeenCalledTimes(2)
    query.value = { group: '2' }
    resolve(list(item(1)))
    expect(await pending).toBeNull()
    expect(balances.data.value).toBeNull()
  })
})
